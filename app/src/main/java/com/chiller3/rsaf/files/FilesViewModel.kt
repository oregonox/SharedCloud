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
import com.chiller3.rsaf.common.CommonFolder
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.setup.SetupType
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.map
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
    /** What an encrypted folder encrypts. */
    val wrapped: String? = null,
) {
    val isVault: Boolean
        get() = type == SetupType.VAULT.rcloneType
}

/** Everything that the user has connected or allowed. */
data class Home(
    val hasAllAccess: Boolean = false,
    /** The internal storage and SD cards. */
    val volumes: List<FileItem> = emptyList(),
    /** Folders that the user has chosen. */
    val folders: List<FileItem> = emptyList(),
    val clouds: List<CloudPlace> = emptyList(),
    /** The folder that is kept in all clouds, if there is one. */
    val common: FileItem? = null,
    /** Folders whose contents are shown decrypted elsewhere. */
    val hidden: Set<String> = emptySet(),
    val loaded: Boolean = false,
) {
    val hasPhone: Boolean
        get() = volumes.isNotEmpty() || folders.isNotEmpty()

    /** What is shown when opening the app. */
    val startTab: FilesTab
        get() = if (common != null || !loaded) FilesTab.Common else FilesTab.All
}

/** What the start page shows. */
sealed interface FilesTab {
    data object Common : FilesTab

    data object All : FilesTab

    data object Phone : FilesTab

    data class Cloud(val remote: String) : FilesTab
}

/** A place whose files could not be listed. */
data class ListingFailure(val place: String, val message: String)

data class Listing(
    val items: List<FileItem> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    /** The start page still shows the files of all other places. */
    val failures: List<ListingFailure> = emptyList(),
    /** The place of every file if there is more than one. */
    val origins: Map<Uri, FileItem> = emptyMap(),
    /** Whole places that are shown like folders. They can only be opened. */
    val places: Set<Uri> = emptySet(),
)

data class Clipboard(
    val items: List<FileItem>,
    val parents: Set<FileItem>,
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

        private const val AUTHORITY_STORAGE = "com.android.externalstorage.documents"

        /** Copies of files that can't be opened directly. They are deleted when locking. */
        fun openedDir(context: Context) = File(context.cacheDir, "opened")
    }

    private val prefs = Preferences(application)

    private val _home = MutableStateFlow(Home())
    val home = _home.asStateFlow()

    // This becomes the page with everything if there is no common folder.
    private val _tab = MutableStateFlow<FilesTab>(FilesTab.Common)
    val tab = _tab.asStateFlow()

    /** The opened folders. This is empty on the start page. */
    private val _path = MutableStateFlow<List<FileItem>>(emptyList())
    val path = _path.asStateFlow()

    /** Where new files go. This is null if more than one place is shown. */
    private val _dir = MutableStateFlow<FileItem?>(null)
    val dir = _dir.asStateFlow()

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

    private val _phoneHintHidden = MutableStateFlow(prefs.filesPhoneHintHidden)
    val phoneHintHidden = _phoneHintHidden.asStateFlow()

    private val _commonHintHidden = MutableStateFlow(prefs.commonHintHidden)
    val commonHintHidden = _commonHintHidden.asStateFlow()

    /** What was last seen in a place, so that the start page is never empty without a reason. */
    private val placeItems = mutableMapOf<Uri, List<FileItem>>()
    private var listJob: Job? = null
    private var homeJob: Job? = null
    // Everything in the current folder, including hidden files.
    private var allItems = emptyList<FileItem>()

    init {
        viewModelScope.launch {
            TransferService.finished.collect(::transferFinished)
        }
        viewModelScope.launch {
            // Other phones may have added files.
            CommonSync.status
                .map { it.running != null }
                .distinctUntilChanged()
                .drop(1)
                .collect { running ->
                    if (!running && _tab.value == FilesTab.Common && _path.value.isEmpty()
                            && _selection.value.isEmpty()) {
                        loadStart(false)
                    }
                }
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

    /** Update the accounts, the access to the device, and the start page if it is shown. */
    fun refreshHome() {
        homeJob?.cancel()
        homeJob = viewModelScope.launch {
            val home = try {
                withContext(Dispatchers.IO) {
                    val app = getApplication<Application>()
                    val common = CommonFolder.cleanUp(prefs::getCommonLastSuccess)
                    val raw = RcloneRpc.remoteConfigsRaw
                    val configs = RcloneRpc.remoteConfigs

                    CommonSync.checkIfNeeded(app, common, CommonFolder.clouds(raw))

                    val hasAllAccess = PhoneAccess.hasAll(app)

                    Home(
                        hasAllAccess = hasAllAccess,
                        volumes = PhoneAccess.volumes(app),
                        // These are already visible with access to everything.
                        folders = PhoneAccess.folders(app).filter {
                            !hasAllAccess || it.uri.authority != AUTHORITY_STORAGE
                        },
                        clouds = raw
                            // These are meant to be hidden.
                            .filterKeys { configs[it]?.hardBlockedOrDefault != true }
                            .filterValues { !CommonFolder.isMember(it) }
                            .map { [name, config] ->
                                CloudPlace(
                                    CloudStore.root(name), config["type"] ?: "", config["remote"])
                            }
                            .sortedBy { it.item.name.lowercase() },
                        common = common.find { it.isMain }
                            ?.let { CommonFolder.files(it, app.getString(R.string.common_tab)) },
                        hidden = raw.values
                            .filter {
                                CommonFolder.isMember(it)
                                        || it["type"] == SetupType.VAULT.rcloneType
                            }
                            .mapNotNullTo(hashSetOf()) { it["remote"] },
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

            // The account may have been removed.
            val tab = _tab.value
            if ((tab == FilesTab.Common && home.common == null)
                    || (tab is FilesTab.Cloud
                            && home.clouds.none { it.item.name == tab.remote })) {
                _tab.value = FilesTab.All
            }

            if (_path.value.isEmpty() && _selection.value.isEmpty()) {
                loadStart(false)
            }
        }
    }

    fun setTab(tab: FilesTab) {
        _tab.value = tab
        load(true)
    }

    fun hidePhoneHint() {
        prefs.filesPhoneHintHidden = true
        _phoneHintHidden.value = true
    }

    fun hideCommonHint() {
        prefs.commonHintHidden = true
        _commonHintHidden.value = true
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

    /** Show the common folder after it was set up. */
    fun openCommon() = openTab(FilesTab.Common)

    /** Show the contents of a remote, for example after it was set up. */
    fun openRemote(remote: String) = openTab(FilesTab.Cloud(remote))

    private fun openTab(tab: FilesTab) {
        _viewing.value = null
        _tab.value = tab
        _path.value = emptyList()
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
        } else if (_tab.value != _home.value.startTab) {
            setTab(_home.value.startTab)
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
            loadStart(!newFolder)
            return
        }

        _dir.value = dir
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

    /** Load the start page, which shows the files of several places at once. */
    private fun loadStart(forget: Boolean) {
        listJob?.cancel()

        val home = _home.value
        val tab = _tab.value
        if (!home.loaded) {
            // This is called again as soon as the places are known.
            _dir.value = null
            _listing.value = Listing(loading = true)
            return
        }

        // The contents of these are shown.
        val opened = mutableListOf<FileItem>()
        // These are shown like folders.
        val places = mutableListOf<FileItem>()
        val vaults = home.clouds.filter { it.isVault }

        if (tab == FilesTab.Common) {
            opened += listOfNotNull(home.common)
        } else if (tab == FilesTab.All) {
            places += listOfNotNull(home.common)
        }
        if (tab == FilesTab.All || tab == FilesTab.Phone) {
            opened += home.volumes.take(1)
            places += home.volumes.drop(1)
            places += home.folders
        }
        if (tab == FilesTab.All) {
            opened += home.clouds.filter { !it.isVault }.map { it.item }
            places += vaults.map { it.item }
        } else if (tab is FilesTab.Cloud) {
            opened += CloudStore.root(tab.remote)
            places += vaults.filter { it.wrapped?.substringBefore(':') == tab.remote }
                .map { it.item }
        }

        _dir.value = if (tab == FilesTab.All) null else opened.firstOrNull()

        val failures = mutableMapOf<Uri, ListingFailure>()
        val pending = opened.mapTo(mutableSetOf()) { it.uri }

        fun publish() {
            val origins = mutableMapOf<Uri, FileItem>()
            val items = places.toMutableList()

            for (place in opened) {
                for (item in placeItems[place.uri] ?: continue) {
                    // The names are unreadable in there. The encrypted folder is shown instead.
                    if (item.isDir && "${place.name}:${item.name}" in home.hidden) {
                        continue
                    }
                    origins[item.uri] = place
                    items += item
                }
            }

            allItems = items
            _listing.value = Listing(
                items = sortFiles(items, _sort.value, _showHidden.value),
                loading = pending.isNotEmpty(),
                failures = opened.mapNotNull { failures[it.uri] },
                origins = origins,
                places = places.mapTo(hashSetOf()) { it.uri },
            )
        }

        publish()

        listJob = viewModelScope.launch {
            for (place in opened) {
                launch {
                    try {
                        placeItems[place.uri] = withContext(Dispatchers.IO) {
                            val store = FileStore.of(getApplication(), place.uri)
                            if (forget && store is CloudStore) {
                                store.forget(place)
                            }
                            store.list(place).filter { !FileRules.isTempName(it.name) }
                        }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        Log.w(TAG, "Failed to list place", e)
                        placeItems.remove(place.uri)
                        failures[place.uri] =
                            ListingFailure(place.name, e.toFilesString(getApplication()))
                    }
                    pending.remove(place.uri)
                    publish()
                }
            }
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

    fun toggleSelection(item: FileItem) {
        // Deleting or moving a whole place would be dangerous.
        if (item.uri !in _listing.value.places) {
            _selection.update { if (item in it) it - item else it + item }
        }
    }

    fun selectAll() {
        val listing = _listing.value
        _selection.value = listing.items.filterTo(linkedSetOf()) { it.uri !in listing.places }
    }

    private fun parentOf(item: FileItem): FileItem? =
        _listing.value.origins[item.uri] ?: _dir.value

    private fun parentsOf(items: Collection<FileItem>): Set<FileItem> =
        items.mapNotNullTo(linkedSetOf(), ::parentOf)

    fun clearSelection() {
        _selection.value = emptySet()
    }

    fun copySelection(move: Boolean) {
        val items = _selection.value.toList()
        _clipboard.value = Clipboard(items, parentsOf(items), move)
        clearSelection()
    }

    fun clearClipboard() {
        _clipboard.value = null
    }

    fun paste() {
        val clipboard = _clipboard.value ?: return
        val target = _dir.value ?: return

        // Copying a folder into itself makes no sense.
        if (clipboard.items.any { item -> _path.value.any { it.uri == item.uri } }) {
            showMessage(string(R.string.files_error_into_itself))
            return
        } else if (clipboard.move && clipboard.parents.any { it.uri == target.uri }) {
            showMessage(string(R.string.files_error_already_here))
            return
        }

        runAction { pasteOrAsk(clipboard, target) }
    }

    private suspend fun pasteOrAsk(clipboard: Clipboard, target: FileItem) {
        val store = FileStore.of(getApplication(), target.uri)
        val names = store.list(target).mapTo(hashSetOf()) { it.name.lowercase() }
        val existing = clipboard.items.count { item ->
            val name = if (store is LocalStore) FileRules.toLocalName(item.name) else item.name
            name.lowercase() in names
        }

        withContext(Dispatchers.Main) {
            // A copy in the same folder always needs a new name.
            if (existing == 0 || clipboard.parents.any { it.uri == target.uri }) {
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
            sourceParents = clipboard.parents,
            target = target,
            move = clipboard.move,
            conflict = conflict,
        ))
    }

    private fun transferFinished(finished: FinishedTransfer) {
        val [request, result] = finished

        val changed = request.sourceParents + request.target
        val shown = _listing.value.origins.values + listOfNotNull(_dir.value)
        if (shown.any { place -> changed.any { it.uri == place.uri } }) {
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
        val target = _dir.value ?: return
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
            pasteOrAsk(Clipboard(uris.map(store::openable), emptySet(), false), target)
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
        val parents = parentsOf(items)

        runAction {
            // Android's own folder for downloads always exists, but better be safe.
            val target = folder ?: PhoneStore.item(
                File(PhoneAccess.phoneRoot, "Download").apply { mkdirs() })

            withContext(Dispatchers.Main) {
                clearSelection()
                startTransfer(Clipboard(items, parents, false), target, Conflict.KEEP_BOTH)
            }
        }
    }

    /** Returns null if the name is fine. */
    fun checkName(name: String, item: FileItem?): String? {
        val dir = (if (item != null) parentOf(item) else _dir.value) ?: return null
        val store = FileStore.of(getApplication(), dir.uri)

        return if (!store.isValidName(name)) {
            string(R.string.files_error_name)
        } else if (allItems.any {
                it != item && it.name.equals(name, ignoreCase = true)
                        && parentOf(it)?.uri == dir.uri
            }) {
            string(R.string.files_error_exists)
        } else {
            null
        }
    }

    fun createDir(name: String) {
        val dir = _dir.value ?: return

        runAction {
            FileStore.of(getApplication(), dir.uri).createDir(dir, name)
            CommonSync.itemsChanged(getApplication(), listOf(dir))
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
            CommonSync.itemsChanged(getApplication(), listOf(item))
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
                CommonSync.itemsChanged(getApplication(), items)
                withContext(Dispatchers.Main) { refresh() }
            }
        }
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
            sourceParents = emptySet(),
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
