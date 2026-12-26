/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.Context
import android.net.Uri
import android.provider.DocumentsContract
import android.util.Log
import androidx.core.net.toFile
import androidx.core.net.toUri
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.RbSearchItem
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.toException
import java.io.File
import java.util.concurrent.ConcurrentHashMap

/** What the user is searching for. */
data class SearchState(
    /** How many folders were opened when the search was started. */
    val depth: Int,
    val everywhere: Boolean,
    /** Whether there is anything else to choose. */
    val canChoose: Boolean,
    val query: String = "",
)

data class SearchResult(
    val items: List<FileItem>,
    val origins: Map<Uri, Origin>,
    /** This is higher than the number of items if there are too many of them. */
    val total: Int,
)

/** The names of all files in some places. All functions can be called by any thread. */
class FileSearch(
    private val context: Context,
    val places: List<FileItem>,
    hidden: Set<String>,
) {
    companion object {
        private val TAG = FileSearch::class.java.simpleName

        /** Nobody looks through more than this. */
        const val LIMIT = 1000

        /** Where a folder is, relative to the place that contains it. */
        private fun relativePath(place: FileItem, parent: Uri): String = when {
            CloudStore.isCloud(place) ->
                DocumentsContract.getDocumentId(parent).removePrefix(CloudStore.doc(place))
            place.uri.scheme == parent.scheme && parent.path != null
                    && !DocumentsContract.isTreeUri(parent) ->
                parent.path!!.removePrefix(place.uri.path!!)
            else -> place.name + DocumentsContract.getDocumentId(parent)
                .removePrefix(DocumentsContract.getDocumentId(place.uri))
                .let { if (it.isEmpty() || it.startsWith('/')) it else "/$it" }
        }.trim('/')
    }

    /** The places that are still being loaded. */
    val pending: MutableSet<Uri> = ConcurrentHashMap.newKeySet<Uri>()
        .apply { places.mapTo(this) { it.uri } }
    val failures = ConcurrentHashMap<Uri, ListingFailure>()

    private val search = Rcbridge.rbNewSearch()
    // Looking up local files again and again would be slow.
    private val items = ConcurrentHashMap<String, FileItem>()

    init {
        for (doc in hidden) {
            // A whole cloud may be encrypted.
            if (!doc.endsWith(':')) {
                search.exclude(doc)
            }
        }
    }

    /** Stop everything that is still going on. */
    fun close() = search.cancel()

    /** Load everything in a place. This blocks until it is done or [close] is called. */
    fun load(place: FileItem) = load(places.indexOf(place).toLong(), place)

    private fun load(index: Long, dir: FileItem) {
        val error = RbError()

        when (val store = FileStore.of(context, dir.uri)) {
            is CloudStore -> if (!search.loadRemote(index, CloudStore.doc(dir), error)) {
                throw error.toException("rbSearchLoadRemote")
            }
            is PhoneStore -> if (!search.loadLocal(index, dir.uri.toFile().path, error)) {
                throw error.toException("rbSearchLoadLocal")
            }
            is DocumentStore -> loadDocuments(index, store, dir)
        }
    }

    private fun loadDocuments(index: Long, store: DocumentStore, root: FileItem) {
        // Everything in a hidden folder is hidden too.
        val pending = ArrayDeque(listOf(root to false))

        while (true) {
            val [dir, dirHidden] = pending.removeFirstOrNull() ?: break
            val children = try {
                store.list(dir)
            } catch (e: Exception) {
                if (dir == root) {
                    throw e
                }
                Log.w(TAG, "Skipping inaccessible folder", e)
                continue
            }

            for (item in children) {
                val hidden = dirHidden || item.name.startsWith('.')
                if (!search.add(index, item.uri.toString(), dir.uri.toString(), item.name,
                        item.isDir, item.size, item.modified, hidden)) {
                    return
                }
                if (item.isDir) {
                    pending += item to hidden
                }
            }
        }
    }

    private fun key(item: FileItem): String = when (FileStore.of(context, item.uri)) {
        is CloudStore -> CloudStore.doc(item)
        is PhoneStore -> item.uri.toFile().path
        is DocumentStore -> item.uri.toString()
    }

    /** A file or folder does not exist anymore. */
    fun remove(item: FileItem) {
        val key = key(item)
        items.remove(key)
        search.remove(key)
    }

    /** A file or folder has got a new name. */
    fun rename(old: FileItem, new: FileItem, origin: Origin) {
        remove(old)

        val index = places.indexOf(origin.place).toLong()
        val parent = key(origin.parent)
        items.remove(key(new))
        search.add(index, key(new), parent, new.name, new.isDir, new.size, new.modified, false)
        if (new.isDir) {
            load(index, new)
        }
    }

    private fun uri(place: FileItem, key: String): Uri = when (FileStore.of(context, place.uri)) {
        is CloudStore -> CloudStore.uri(key)
        is PhoneStore -> File(key).toUri()
        is DocumentStore -> Uri.parse(key)
    }

    private fun item(place: FileItem, found: RbSearchItem): FileItem =
        items.getOrPut(found.doc) {
            val uri = uri(place, found.doc)

            if (FileStore.of(context, uri) is PhoneStore) {
                PhoneStore.item(uri.toFile())
            } else {
                FileItem(uri, found.name, found.isDir, found.size, found.modTime)
            }
        }

    /** Get what has been loaded so far. */
    fun find(query: String, showHidden: Boolean): SearchResult {
        val result = search.find(query, showHidden, LIMIT.toLong())
        val origins = mutableMapOf<Uri, Origin>()

        val items = (0 until result.size()).mapNotNull { index ->
            val found = result.get(index)
            val place = places[found.place.toInt()]
            val item = item(place, found)
            if (FileRules.isTempName(item.name)) {
                return@mapNotNull null
            }

            val parentUri = uri(place, found.parent)
            val folder = relativePath(place, parentUri)
            val parent = if (parentUri == place.uri) {
                place
            } else {
                FileItem(parentUri, folder.substringAfterLast('/'), true)
            }
            origins[item.uri] = Origin(parent, place, folder)
            item
        }

        return SearchResult(items, origins, result.total.toInt())
    }
}
