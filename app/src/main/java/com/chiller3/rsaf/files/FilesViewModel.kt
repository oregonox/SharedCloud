/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.app.Application
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.SystemClock
import android.provider.DocumentsContract
import android.util.Log
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.setup.SetupType
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException
import java.text.Collator
import java.util.UUID

enum class FileSort {
    NAME,
    DATE,
    SIZE,
}

data class CloudPlace(
    val item: FileItem,
    /** The type of the remote in rclone. */
    val type: String,
    val usage: RcloneRpc.Usage? = null,
)

data class Home(
    val hasAllAccess: Boolean = false,
    val volumes: List<FileItem> = emptyList(),
    val folders: List<FileItem> = emptyList(),
    val clouds: List<CloudPlace> = emptyList(),
    val loaded: Boolean = false,
)

data class Listing(
    val items: List<FileItem> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
)

data class Clipboard(
    val items: List<FileItem>,
    val parent: FileItem?,
    val move: Boolean,
)

/** A paste where the user has to decide what happens with existing files. */
data class PendingPaste(
    val clipboard: Clipboard,
    val target: FileItem,
    val existing: Int,
)

sealed interface FilesEvent {
    data class Message(val text: String) : FilesEvent

    data class Open(val uri: Uri, val mimeType: String, val choose: Boolean) : FilesEvent

    data class Share(val uris: List<Uri>, val mimeType: String) : FilesEvent
}

class FilesViewModel(application: Application) : AndroidViewModel(application) {
    companion object {
        private val TAG = FilesViewModel::class.java.simpleName

        private const val USAGE_MAX_AGE_MS = 5 * 60 * 1000L

        /** Copies of files that can't be opened directly. They are deleted when locking. */
        fun openedDir(context: Context) = File(context.cacheDir, "opened")
    }

    private val prefs = Preferences(application)

    private val _home = MutableStateFlow(Home())
    val home = _home.asStateFlow()

    /** The opened folders. This is empty on the start page. */
    private val _path = MutableStateFlow<List<FileItem>>(emptyList())
    val path = _path.asStateFlow()

    private val _listing = MutableStateFlow(Listing())
    val listing = _listing.asStateFlow()

    private val _selection = MutableStateFlow<Set<FileItem>>(emptySet())
    val selection = _selection.asStateFlow()

    private val _clipboard = MutableStateFlow<Clipboard?>(null)
    val clipboard = _clipboard.asStateFlow()

    private val _pendingPaste = MutableStateFlow<PendingPaste?>(null)
    val pendingPaste = _pendingPaste.asStateFlow()

    /** The file that is shown inside the app. */
    private val _viewing = MutableStateFlow<FileItem?>(null)
    val viewing = _viewing.asStateFlow()

    /** Whether something that blocks further actions is going on. */
    private val _busy = MutableStateFlow(false)
    val busy = _busy.asStateFlow()

    private val _failures = MutableStateFlow<List<TransferFailure>>(emptyList())
    val failures = _failures.asStateFlow()

    private val _events = MutableStateFlow<List<FilesEvent>>(emptyList())
    val events = _events.asStateFlow()

    private val _sort = MutableStateFlow(prefs.filesSort)
    val sort = _sort.asStateFlow()

    private val _showHidden = MutableStateFlow(prefs.filesShowHidden)
    val showHidden = _showHidden.asStateFlow()

    private val usageTimes = mutableMapOf<FileItem, Long>()
    private var listJob: Job? = null
    private var homeJob: Job? = null
    // Everything in the current folder, including hidden files.
    private var allItems = emptyList<FileItem>()

    init {
        refreshHome()

        viewModelScope.launch {
            TransferService.finished.collect(::transferFinished)
        }
    }

    private fun string(id: Int, vararg args: Any): String =
        getApplication<Application>().getString(id, *args)

    private fun plural(id: Int, count: Int): String =
        getApplication<Application>().resources.getQuantityString(id, count, count)

    private fun addEvent(event: FilesEvent) = _events.update { it + event }

    private fun showMessage(text: String) = addEvent(FilesEvent.Message(text))

    fun acknowledgeEvent() = _events.update { it.drop(1) }

    fun acknowledgeFailures() = _failures.update { emptyList() }

    /** Run something that changes files and then refresh the current folder. */
    private fun runAction(block: suspend () -> Unit) {
        if (_busy.value) {
            return
        }
        _busy.value = true

        viewModelScope.launch {
            try {
                withContext(Dispatchers.IO) { block() }
            } catch (e: Exception) {
                Log.w(TAG, "Action failed", e)
                showMessage(e.toFilesString(getApplication()))
            } finally {
                _busy.value = false
            }
        }
    }

    fun refreshHome() {
        homeJob?.cancel()
        homeJob = viewModelScope.launch {
            val usages = _home.value.clouds.associate { it.item to it.usage }

            val home = try {
                withContext(Dispatchers.IO) {
                    val app = getApplication<Application>()
                    val configs = RcloneRpc.remoteConfigs

                    Home(
                        hasAllAccess = PhoneAccess.hasAll(app),
                        volumes = PhoneAccess.volumes(app),
                        folders = PhoneAccess.folders(app),
                        clouds = RcloneRpc.remoteConfigsRaw
                            // These are meant to be hidden.
                            .filterKeys { configs[it]?.hardBlockedOrDefault != true }
                            .map { [name, config] ->
                                val item = CloudStore.root(name)
                                CloudPlace(item, config["type"] ?: "", usages[item])
                            }
                            .sortedBy { it.item.name.lowercase() },
                        loaded = true,
                    )
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                Log.w(TAG, "Failed to list places", e)
                showMessage(e.toFilesString(getApplication()))
                return@launch
            }
            _home.value = home

            // This needs the network, so it must not delay anything else.
            val now = SystemClock.elapsedRealtime()
            for (cloud in home.clouds) {
                val updated = usageTimes[cloud.item]
                if (updated != null && now - updated < USAGE_MAX_AGE_MS) {
                    continue
                }

                launch {
                    val usage = try {
                        withContext(Dispatchers.IO) {
                            RcloneRpc.getUsage("${cloud.item.name}:")
                        }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        Log.d(TAG, "Usage not available", e)
                        return@launch
                    }

                    usageTimes[cloud.item] = now
                    _home.update { home ->
                        home.copy(clouds = home.clouds.map {
                            if (it.item == cloud.item) it.copy(usage = usage) else it
                        })
                    }
                }
            }
        }
    }

    fun open(item: FileItem) {
        if (item.isDir) {
            _path.update { it + item }
            load(true)
        } else if (item.isImage || (item.isText && item.size <= TextLoader.MAX_SIZE)) {
            _viewing.value = item
        } else {
            openExternally(item, false)
        }
    }

    /** Show the contents of a remote, for example after it was set up. */
    fun openRemote(remote: String) {
        _viewing.value = null
        _path.value = listOf(CloudStore.root(remote))
        load(true)
    }

    /** Returns false if there is nothing to go back to. */
    fun goBack(): Boolean {
        if (_viewing.value != null) {
            _viewing.value = null
        } else if (_selection.value.isNotEmpty()) {
            clearSelection()
        } else if (_path.value.isNotEmpty()) {
            _path.update { it.dropLast(1) }
            load(true)
        } else {
            return false
        }
        return true
    }

    fun view(item: FileItem) {
        _viewing.value = item
    }

    private fun load(newFolder: Boolean) {
        listJob?.cancel()
        clearSelection()

        val dir = _path.value.lastOrNull()
        if (dir == null) {
            allItems = emptyList()
            _listing.value = Listing()
            refreshHome()
            return
        }

        if (newFolder) {
            allItems = emptyList()
            _listing.value = Listing(loading = true)
        } else {
            _listing.update { it.copy(loading = true) }
        }

        listJob = viewModelScope.launch {
            // The request itself can't be cancelled, but its result is ignored in that case.
            val listing = try {
                val items = withContext(Dispatchers.IO) {
                    val store = FileStore.of(getApplication(), dir.uri)
                    if (!newFolder && store is CloudStore) {
                        store.forget(dir)
                    }
                    store.list(dir)
                }
                allItems = items.filter { !FileRules.isTempName(it.name) }
                Listing(items = arrange(allItems))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                Log.w(TAG, "Failed to list folder", e)
                allItems = emptyList()
                Listing(error = e.toFilesString(getApplication()))
            }
            _listing.value = listing
        }
    }

    fun refresh() = load(false)

    private suspend fun arrange(items: List<FileItem>): List<FileItem> {
        val sort = _sort.value
        val showHidden = _showHidden.value

        return withContext(Dispatchers.Default) { sortFiles(items, sort, showHidden) }
    }

    private fun rearrange() {
        viewModelScope.launch {
            val items = arrange(allItems)
            _listing.update { it.copy(items = items) }
        }
    }

    fun setSort(sort: FileSort) {
        prefs.filesSort = sort
        _sort.value = sort
        rearrange()
    }

    fun setShowHidden(enabled: Boolean) {
        prefs.filesShowHidden = enabled
        _showHidden.value = enabled
        rearrange()
    }

    fun toggleSelection(item: FileItem) =
        _selection.update { if (item in it) it - item else it + item }

    fun selectAll() {
        _selection.value = _listing.value.items.toSet()
    }

    fun clearSelection() {
        _selection.value = emptySet()
    }

    fun copySelection(move: Boolean) {
        _clipboard.value = Clipboard(_selection.value.toList(), _path.value.lastOrNull(), move)
        clearSelection()
    }

    fun clearClipboard() {
        _clipboard.value = null
    }

    fun paste() {
        val clipboard = _clipboard.value ?: return
        val target = _path.value.lastOrNull() ?: return

        // Copying a folder into itself makes no sense.
        if (clipboard.items.any { item -> _path.value.any { it.uri == item.uri } }) {
            showMessage(string(R.string.files_error_into_itself))
            return
        } else if (clipboard.move && clipboard.parent?.uri == target.uri) {
            showMessage(string(R.string.files_error_already_here))
            return
        }

        checkConflicts(clipboard, target)
    }

    private fun checkConflicts(clipboard: Clipboard, target: FileItem) = runAction {
        val store = FileStore.of(getApplication(), target.uri)
        val names = store.list(target).mapTo(hashSetOf()) { it.name.lowercase() }
        val existing = clipboard.items.count { item ->
            val name = if (store is LocalStore) FileRules.toLocalName(item.name) else item.name
            name.lowercase() in names
        }

        withContext(Dispatchers.Main) {
            // A copy in the same folder always needs a new name.
            if (existing == 0 || clipboard.parent?.uri == target.uri) {
                startTransfer(clipboard, target, Conflict.KEEP_BOTH)
            } else {
                _pendingPaste.value = PendingPaste(clipboard, target, existing)
            }
        }
    }

    fun resolveConflict(conflict: Conflict?) {
        val pending = _pendingPaste.value ?: return
        _pendingPaste.value = null

        if (conflict != null) {
            startTransfer(pending.clipboard, pending.target, conflict)
        }
    }

    private fun startTransfer(clipboard: Clipboard, target: FileItem, conflict: Conflict) {
        _clipboard.value = null

        TransferService.start(getApplication(), TransferRequest(
            sources = clipboard.items,
            sourceParent = clipboard.parent,
            target = target,
            move = clipboard.move,
            conflict = conflict,
        ))
    }

    private fun transferFinished(finished: FinishedTransfer) {
        val [request, result] = finished

        val current = _path.value.lastOrNull()?.uri
        if (current != null
            && (current == request.target.uri || current == request.sourceParent?.uri)) {
            refresh()
        }

        // Files that were chosen in Android's file picker.
        releaseImported(request.sources)

        _failures.update { it + result.failures }

        if (result.cancelled) {
            showMessage(string(R.string.files_transfer_cancelled))
        } else if (result.failures.isEmpty()) {
            showMessage(if (result.files == 0 && result.skipped > 0) {
                plural(R.plurals.files_transfer_skipped, result.skipped)
            } else if (request.move) {
                string(R.string.files_transfer_moved)
            } else {
                string(R.string.files_transfer_copied)
            })
        }
    }

    /** Copy files that were chosen in Android's file picker into the current folder. */
    fun import(uris: List<Uri>) {
        val target = _path.value.lastOrNull() ?: return
        if (uris.isEmpty()) {
            return
        }

        val resolver = getApplication<Application>().contentResolver
        for (uri in uris) {
            try {
                // Otherwise, the access ends when the activity is closed.
                resolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
            } catch (e: SecurityException) {
                Log.w(TAG, "Access can't be persisted", e)
            }
        }

        runAction {
            val store = DocumentStore(resolver)
            val clipboard = Clipboard(uris.map(store::openable), null, false)

            withContext(Dispatchers.Main) {
                // The current action is this one.
                _busy.value = false
                checkConflicts(clipboard, target)
            }
        }
    }

    private fun releaseImported(sources: List<FileItem>) {
        val resolver = getApplication<Application>().contentResolver
        val imported = resolver.persistedUriPermissions
            .map { it.uri }
            .filter { !DocumentsContract.isTreeUri(it) }

        for (uri in imported) {
            if (sources.any { it.uri == uri }) {
                resolver.releasePersistableUriPermission(
                    uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
        }
    }

    /** Save to the device without having to go there first. */
    fun download(folder: FileItem?) {
        val items = _selection.value.toList()
        val parent = _path.value.lastOrNull()

        runAction {
            // Android's own folder for downloads always exists, but better be safe.
            val target = folder ?: PhoneStore.item(
                File(PhoneAccess.phoneRoot, "Download").apply { mkdirs() })

            withContext(Dispatchers.Main) {
                clearSelection()
                startTransfer(Clipboard(items, parent, false), target, Conflict.KEEP_BOTH)
            }
        }
    }

    /** Returns null if the name is fine. */
    fun checkName(name: String, item: FileItem?): String? {
        val dir = _path.value.lastOrNull() ?: return null
        val store = FileStore.of(getApplication(), dir.uri)

        return if (!store.isValidName(name)) {
            string(R.string.files_error_name)
        } else if (allItems.any { it != item && it.name.equals(name, ignoreCase = true) }) {
            string(R.string.files_error_exists)
        } else {
            null
        }
    }

    fun createDir(name: String) {
        val dir = _path.value.lastOrNull() ?: return

        runAction {
            FileStore.of(getApplication(), dir.uri).createDir(dir, name)
            withContext(Dispatchers.Main) { refresh() }
        }
    }

    fun rename(item: FileItem, name: String) {
        if (item.name == name) {
            clearSelection()
            return
        }

        runAction {
            FileStore.of(getApplication(), item.uri).rename(item, name)
            withContext(Dispatchers.Main) { refresh() }
        }
    }

    fun deleteSelection() {
        val items = _selection.value.toList()

        runAction {
            try {
                for (item in items) {
                    FileStore.of(getApplication(), item.uri).delete(item)
                }
            } finally {
                withContext(Dispatchers.Main) { refresh() }
            }
        }
    }

    fun removeFolder(folder: FileItem) {
        PhoneAccess.removeFolder(getApplication(), folder)
        refreshHome()
    }

    /** Open a file in another app. */
    fun openExternally(item: FileItem, choose: Boolean) = runAction {
        addEvent(FilesEvent.Open(shareableUri(item), item.mimeType, choose))
    }

    fun shareSelection() {
        val items = _selection.value.filter { !it.isDir }
        if (items.isEmpty()) {
            showMessage(string(R.string.files_error_share_folder))
            return
        }

        runAction {
            val types = items.map { it.mimeType }.distinct()
            addEvent(FilesEvent.Share(
                uris = items.map(::shareableUri),
                mimeType = types.singleOrNull() ?: "*/*",
            ))
        }
    }

    /** Get a URI that other apps can be allowed to read. */
    private fun shareableUri(item: FileItem): Uri {
        val app = getApplication<Application>()

        return when (FileStore.of(app, item.uri)) {
            is PhoneStore -> OpenedFileProvider.uri(app, File(item.uri.path!!))
            is DocumentStore -> item.uri
            is CloudStore -> if (item.size > 0) {
                item.uri
            } else {
                // Android refuses to read anything if the size is unknown, which is the case for
                // Google Docs.
                OpenedFileProvider.uri(app, downloadToCache(item))
            }
        }
    }

    private fun downloadToCache(item: FileItem): File {
        val dir = File(openedDir(getApplication()), UUID.randomUUID().toString())
        if (!dir.mkdirs()) {
            throw FilesException(R.string.files_error_no_access)
        }

        val transfer = FileTransfer(getApplication(), TransferRequest(
            sources = listOf(item),
            sourceParent = null,
            target = PhoneStore.item(dir),
            move = false,
            conflict = Conflict.KEEP_BOTH,
        ))
        transfer.run().failures.firstOrNull()?.let {
            throw IOException(it.message)
        }

        return dir.listFiles()!!.first()
    }
}

/** Folders always come first. */
fun sortFiles(items: List<FileItem>, sort: FileSort, showHidden: Boolean): List<FileItem> {
    val collator = Collator.getInstance().apply { strength = Collator.SECONDARY }
    val byName = Comparator<FileItem> { a, b -> collator.compare(a.name, b.name) }
        .thenBy { it.name }

    val order = when (sort) {
        FileSort.NAME -> byName
        FileSort.DATE -> compareByDescending<FileItem> { it.modified }.then(byName)
        FileSort.SIZE -> compareByDescending<FileItem> { it.size }.then(byName)
    }

    return items
        .filter { showHidden || !it.name.startsWith('.') }
        .sortedWith(compareByDescending<FileItem> { it.isDir }.then(order))
}

/** Whether an encrypted folder can be recognized by the type of its remote. */
val CloudPlace.isVault: Boolean
    get() = type == SetupType.VAULT.rcloneType
