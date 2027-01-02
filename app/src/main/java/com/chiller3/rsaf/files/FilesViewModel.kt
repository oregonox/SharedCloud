/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.app.Application
import android.content.Context
import android.content.Intent
import android.net.Uri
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
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException
import java.util.UUID
import kotlin.time.Duration.Companion.milliseconds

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

/** Where a file is if this is not the same for all shown files. */
data class Origin(
    val parent: FileItem,
    /** The account, the encrypted folder, or the storage of the device. */
    val place: FileItem,
    /** The path of the parent in there. This is only set for search results. */
    val folder: String? = null,
)

data class Listing(
    val items: List<FileItem> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    /** The start page still shows the files of all other places. */
    val failures: List<ListingFailure> = emptyList(),
    val origins: Map<Uri, Origin> = emptyMap(),
    /** Whole places that are shown like folders. They can only be opened. */
    val places: Set<Uri> = emptySet(),
    /** When the files were created. This is only loaded if they are sorted by it. */
    val created: Map<Uri, Long> = emptyMap(),
    /** How many search results are not shown because there are too many. */
    val omitted: Int = 0,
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

        /** Wait until the user stops typing. */
        private val SEARCH_DELAY = 250.milliseconds
        /** How often the results are updated while the files are still being loaded. */
        private val SEARCH_INTERVAL = 500.milliseconds

        /** The dates of files in search results are only loaded for this many folders. */
        private const val MAX_CREATED_DIRS = 50
        private const val PARALLEL_CREATED_DIRS = 4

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

    private val _order = MutableStateFlow(prefs.filesOrder)
    val order = _order.asStateFlow()

    private val _search = MutableStateFlow<SearchState?>(null)
    val search = _search.asStateFlow()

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

    /** The files to search in. They are loaded once the user enters something. */
    private var fileSearch: FileSearch? = null
    private var fileSearchJob: Job? = null

    // When files were created. This is only loaded if the files are sorted by it.
    private val created = mutableMapOf<Uri, Long>()
    private val createdDirs = mutableSetOf<Uri>()
    private var createdJob: Job? = null

    /** Whether the search results are shown and not a folder that was found. */
    private val isSearching: Boolean
        get() = _search.value?.depth == _path.value.size

    private val isStartPage: Boolean
        get() = _path.value.isEmpty() && !isSearching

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
                    if (!running && _tab.value == FilesTab.Common && isStartPage
                            && _selection.value.isEmpty()) {
                        loadStart(false)
                    }
                }
        }
    }

    override fun onCleared() = forgetSearch()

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
                    CommonSync.claim(app)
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
                            .filterValues { !CommonFolder.isInternal(it) }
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

            if (isStartPage && _selection.value.isEmpty()) {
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
        stopSearch()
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
        } else if (isSearching) {
            stopSearch()
            load(true)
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

        if (isSearching) {
            if (newFolder) {
                _listing.value = Listing(loading = true)
            }
            loadSearch(!newFolder)
            return
        }
        forgetCreated()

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
                val hidden = _home.value.hidden
                allItems = items.filter {
                    // The names are unreadable in the latter.
                    !FileRules.isTempName(it.name)
                            && !(it.isDir && CloudStore.isCloud(it) && CloudStore.doc(it) in hidden)
                }
                arrange(Listing(), allItems)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                Log.w(TAG, "Failed to list folder", e)
                allItems = emptyList()
                Listing(error = e.toFilesString(getApplication()))
            }
            _listing.value = listing
            loadCreated()
        }
    }

    /** Load the start page, which shows the files of several places at once. */
    private fun loadStart(forget: Boolean) {
        listJob?.cancel()
        forgetCreated()

        val home = _home.value
        val tab = _tab.value
        if (!home.loaded) {
            // This is called again as soon as the places are known.
            _dir.value = null
            _listing.value = Listing(loading = true)
            return
        }

        val [opened, places] = places(home, tab)

        _dir.value = if (tab == FilesTab.All) null else opened.firstOrNull()

        val failures = mutableMapOf<Uri, ListingFailure>()
        val pending = opened.mapTo(mutableSetOf()) { it.uri }

        fun publish() {
            val origins = mutableMapOf<Uri, Origin>()
            val items = places.toMutableList<FileItem>()

            for (place in opened) {
                for (item in placeItems[place.uri] ?: continue) {
                    // The names are unreadable in there. The encrypted folder is shown instead.
                    if (item.isDir && "${place.name}:${item.name}" in home.hidden) {
                        continue
                    }
                    origins[item.uri] = Origin(place, place)
                    items += item
                }
            }

            allItems = items
            val dates = shownDates()
            _listing.value = Listing(
                items = sortFiles(items, _order.value, _showHidden.value, dates),
                created = dates,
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
                    loadCreated()
                }
            }
        }
    }

    /**
     * Get the places on a page of the start page. The contents of the first ones are shown, while
     * the other ones are shown like folders.
     */
    private fun places(home: Home, tab: FilesTab): Pair<List<FileItem>, List<FileItem>> {
        val opened = mutableListOf<FileItem>()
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

        return opened to places
    }

    fun startSearch() {
        stopSearch()

        val isAll = _path.value.isEmpty() && _tab.value == FilesTab.All
        _search.value = SearchState(
            depth = _path.value.size,
            everywhere = isAll,
            canChoose = !isAll,
        )
        load(true)
    }

    private fun stopSearch() {
        _search.value = null
        forgetSearch()
    }

    private fun forgetSearch() {
        fileSearchJob?.cancel()
        fileSearchJob = null
        fileSearch?.close()
        fileSearch = null
    }

    fun setSearchQuery(query: String) {
        val search = _search.value ?: return
        if (isSearching && search.query != query) {
            _search.value = search.copy(query = query)
            loadSearch(false, wait = true)
        }
    }

    fun setSearchEverywhere(everywhere: Boolean) {
        val search = _search.value ?: return
        if (isSearching && search.everywhere != everywhere) {
            _search.value = search.copy(everywhere = everywhere)
            loadSearch(true)
        }
    }

    /** Show the results. The files are only loaded once for each search. */
    private fun loadSearch(restart: Boolean, wait: Boolean = false) {
        listJob?.cancel()
        if (restart) {
            forgetSearch()
            forgetCreated()
        }

        val state = _search.value ?: return
        _dir.value = null
        if (state.query.isBlank()) {
            allItems = emptyList()
            _listing.value = Listing()
            return
        }

        val previous = fileSearch
        val search = previous ?: newSearch(state)
        if (previous == null) {
            _listing.value = Listing(loading = true)
        } else {
            _listing.update { it.copy(loading = true) }
        }

        listJob = viewModelScope.launch {
            if (wait) {
                delay(SEARCH_DELAY)
            }

            while (true) {
                // The last files may be added at any time, so check this before searching.
                val loading = search.pending.isNotEmpty()
                val result = withContext(Dispatchers.IO) {
                    search.find(state.query, _showHidden.value)
                }

                allItems = result.items
                _listing.value = arrange(
                    Listing(
                        loading = loading,
                        failures = search.places.mapNotNull { search.failures[it.uri] },
                        origins = result.origins,
                        omitted = (result.total - FileSearch.LIMIT).coerceAtLeast(0),
                    ),
                    allItems,
                )
                if (!loading) {
                    break
                }
                delay(SEARCH_INTERVAL)
            }

            loadCreated()
        }
    }

    private fun newSearch(state: SearchState): FileSearch {
        val home = _home.value
        val dir = _path.value.lastOrNull()
        val places = if (dir != null && !state.everywhere) {
            listOf(dir)
        } else {
            val [opened, places] =
                places(home, if (state.everywhere) FilesTab.All else _tab.value)
            opened + places
        }

        val search = FileSearch(getApplication(), places, home.hidden)
        fileSearch = search
        fileSearchJob = viewModelScope.launch {
            for (place in places) {
                launch {
                    try {
                        withContext(Dispatchers.IO) { search.load(place) }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        Log.w(TAG, "Failed to search in place", e)
                        search.failures[place.uri] =
                            ListingFailure(place.name, e.toFilesString(getApplication()))
                    }
                    search.pending.remove(place.uri)
                }
            }
        }
        return search
    }

    /** Show the folder that contains a search result. */
    fun openParent(item: FileItem) {
        val origin = _listing.value.origins[item.uri] ?: return
        open(origin.parent)
    }

    private fun forgetCreated() {
        createdJob?.cancel()
        createdDirs.clear()
    }

    /** Load when the shown files were created, if that's needed. */
    private fun loadCreated() {
        if (_order.value.sort != FileSort.CREATED) {
            return
        }

        val previous = createdJob
        createdJob = viewModelScope.launch {
            // This may load the same folders.
            previous?.join()

            val listing = _listing.value
            val dirs = listing.items
                .filter { it.uri !in listing.places }
                .mapNotNullTo(linkedSetOf(), ::parentOf)
                .filter { it.uri !in createdDirs }
                .take(MAX_CREATED_DIRS)
            val semaphore = Semaphore(PARALLEL_CREATED_DIRS)
            for (dir in dirs) {
                launch {
                    val dates = try {
                        semaphore.withPermit {
                            withContext(Dispatchers.IO) { CreationDates.list(getApplication(), dir) }
                        }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        // The date of the last change is used instead.
                        Log.w(TAG, "Failed to load creation dates", e)
                        emptyMap()
                    }
                    createdDirs += dir.uri
                    created += dates
                    rearrange()
                }
            }
        }
    }

    fun refresh() = load(false)

    private fun shownDates(): Map<Uri, Long> =
        if (_order.value.sort == FileSort.CREATED) created.toMap() else emptyMap()

    private suspend fun arrange(listing: Listing, items: List<FileItem>): Listing {
        val order = _order.value
        val showHidden = _showHidden.value
        val dates = shownDates()

        return listing.copy(
            items = withContext(Dispatchers.Default) {
                sortFiles(items, order, showHidden, dates)
            },
            created = dates,
        )
    }

    private fun rearrange() {
        viewModelScope.launch {
            val current = allItems
            val arranged = arrange(Listing(), current)
            // Something else may have been opened in the meantime.
            if (allItems === current) {
                _listing.update { it.copy(items = arranged.items, created = arranged.created) }
            }
        }
    }

    fun setOrder(order: FileOrder) {
        prefs.filesOrder = order
        _order.value = order
        rearrange()
        loadCreated()
    }

    fun setShowHidden(enabled: Boolean) {
        prefs.filesShowHidden = enabled
        _showHidden.value = enabled
        if (isSearching) {
            loadSearch(false)
        } else {
            rearrange()
        }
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
        _listing.value.origins[item.uri]?.parent ?: _dir.value

    private fun parentsOf(items: Collection<FileItem>): Set<FileItem> =
        items.mapNotNullTo(linkedSetOf(), ::parentOf)

    /** Search results can contain a folder and also what is in it. */
    private fun selectedItems(): List<FileItem> {
        val items = _selection.value.toList()
        val dirs = items.filter { it.isDir }
        return items.filter { item -> dirs.none(item::isInside) }
    }

    fun clearSelection() {
        _selection.value = emptySet()
    }

    fun copySelection(move: Boolean) {
        val items = selectedItems()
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
        if (clipboard.items.any { it.uri == target.uri || target.isInside(it) }) {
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

    private suspend fun transferFinished(finished: FinishedTransfer) {
        val [request, result] = finished

        val changed = (request.sourceParents + request.target).mapTo(hashSetOf()) { it.uri }
        // Loading all files again would take a long time.
        fileSearch?.let { search ->
            if (request.move && !result.cancelled && result.failures.isEmpty()
                    && result.skipped == 0) {
                withContext(Dispatchers.IO) { request.sources.forEach(search::remove) }
            }
        }
        if (isSearching) {
            loadSearch(false)
        } else if (_listing.value.origins.values.any { it.parent.uri in changed }
                || _dir.value?.uri in changed) {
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
        val items = selectedItems()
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

    /** Change the files that are searched and then show the results or the current folder. */
    private suspend fun updateSearch(block: (FileSearch) -> Unit) {
        fileSearch?.let {
            try {
                withContext(Dispatchers.IO) { block(it) }
            } catch (e: IOException) {
                Log.w(TAG, "Failed to update search", e)
            }
        }
        clearSelection()
        if (isSearching) {
            loadSearch(false)
        } else {
            refresh()
        }
    }

    fun rename(item: FileItem, name: String) {
        if (item.name == name) {
            clearSelection()
            return
        }

        val parent = parentOf(item) ?: return
        val origin = _listing.value.origins[item.uri]?.takeIf { isSearching }

        runAction {
            val store = FileStore.of(getApplication(), item.uri)
            // Not all files in the folder are known when searching.
            if (store.list(parent).any {
                    it.uri != item.uri && it.name.equals(name, ignoreCase = true)
                }) {
                throw FilesException(R.string.files_error_exists)
            }

            val renamed = store.rename(item, name)
            CommonSync.itemsChanged(getApplication(), listOf(item))
            withContext(Dispatchers.Main) {
                updateSearch {
                    if (origin != null) {
                        it.rename(item, renamed, origin)
                    } else {
                        it.remove(item)
                    }
                }
            }
        }
    }

    fun deleteSelection() {
        val items = selectedItems()

        runAction {
            val deleted = mutableListOf<FileItem>()
            try {
                for (item in items) {
                    FileStore.of(getApplication(), item.uri).delete(item)
                    deleted += item
                }
            } finally {
                CommonSync.itemsChanged(getApplication(), items)
                withContext(Dispatchers.Main) {
                    updateSearch { deleted.forEach(it::remove) }
                }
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
