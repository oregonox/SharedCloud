/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.DocumentsContract
import android.util.Base64
import android.util.Log
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.core.Documents
import com.chiller3.rsaf.files.DocumentStore
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.FilesException
import com.chiller3.rsaf.files.PhoneAccess
import org.json.JSONArray
import org.json.JSONObject
import java.io.FileNotFoundException
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicInteger

/**
 * Gives the shared code access to files that don't have a path: the folders and files that the user
 * has chosen in Android's file picker. Their IDs start with "//", followed by two parts that say
 * which one it is:
 *
 * * `//<encoded URI>/<name of the folder>/name/name`
 * * `//choisis/<number>/<name of the file>`
 */
class SharedDocuments(
    context: Context,
    private val folders: () -> List<FileItem> = { PhoneAccess.folders(context) },
) : Documents {
    companion object {
        private val TAG = SharedDocuments::class.java.simpleName

        private const val PICKED = "choisis"
        private const val BASE64_FLAGS =
            Base64.URL_SAFE or Base64.NO_PADDING or Base64.NO_WRAP

        fun isDocument(id: String) = id.startsWith("//")

        /** Names of other apps must not be able to look like a path. */
        private fun safeName(name: String): String =
            name.replace('/', '_').let { if (it.isEmpty() || it == "." || it == "..") "_" else it }
    }

    private val context = context.applicationContext
    private val resolver = this.context.contentResolver
    private val store = DocumentStore(resolver)

    private val pickedCount = AtomicInteger()
    private val picked = ConcurrentHashMap<String, FileItem>()
    /** Looking for a file by its name needs a listing of every parent folder. */
    private val known = ConcurrentHashMap<String, FileItem>()

    private fun notFound() = FileNotFoundException(context.getString(R.string.files_error_not_found))

    fun folderId(folder: FileItem): String {
        val treeUri = DocumentsContract.buildTreeDocumentUri(
            folder.uri.authority, DocumentsContract.getTreeDocumentId(folder.uri))
        val key = Base64.encodeToString(treeUri.toString().toByteArray(), BASE64_FLAGS)
        return "//$key/${safeName(folder.name)}"
    }

    /** Remember a file that the user has chosen. This returns its ID. */
    fun addPicked(uri: Uri): String {
        try {
            // Otherwise, the access ends when the activity is closed.
            resolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
        } catch (e: SecurityException) {
            Log.w(TAG, "Access can't be persisted", e)
        }

        val item = store.openable(uri)
        val id = "//$PICKED/${pickedCount.incrementAndGet()}/${safeName(item.name)}"
        picked[id] = item
        return id
    }

    /** Forget the files that were chosen earlier. They must not be needed anymore. */
    fun releasePicked() {
        picked.clear()

        for (permission in resolver.persistedUriPermissions) {
            if (!DocumentsContract.isTreeUri(permission.uri)) {
                try {
                    resolver.releasePersistableUriPermission(
                        permission.uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
                } catch (e: SecurityException) {
                    Log.w(TAG, "Access was already released", e)
                }
            }
        }
    }

    private fun <T> friendly(block: () -> T): T = try {
        block()
    } catch (e: FilesException) {
        throw IOException(context.getString(e.messageId), e)
    } catch (e: FileNotFoundException) {
        Log.w(TAG, "File not found", e)
        throw notFound()
    } catch (e: IOException) {
        throw e
    } catch (e: SecurityException) {
        Log.w(TAG, "Access denied", e)
        throw IOException(context.getString(R.string.files_error_no_access), e)
    } catch (e: RuntimeException) {
        // The apps that provide the files throw all kinds of exceptions.
        Log.w(TAG, "Unexpected failure", e)
        throw IOException(e.message ?: context.getString(R.string.files_error_no_access), e)
    }

    private fun root(id: String): FileItem? {
        if (id.count { it == '/' } > 3) {
            return null
        }
        // Also check that the user still allows it.
        return folders().find { folderId(it) == id } ?: throw notFound()
    }

    private fun children(dirId: String, dir: FileItem): Map<String, FileItem> {
        val items = store.list(dir)
        val children = HashMap<String, FileItem>()
        for (item in items) {
            if (children.put("$dirId/${safeName(item.name)}", item) != null) {
                // Otherwise, one of them would be hidden and could get lost.
                throw FilesException(R.string.files_error_duplicate)
            }
        }

        known.keys.removeAll { it.startsWith("$dirId/") && it.indexOf('/', dirId.length + 1) < 0 }
        known.putAll(children)
        return children
    }

    fun find(id: String): FileItem {
        picked[id]?.let { return it }
        known[id]?.let { return it }
        root(id)?.let { return it }

        val parent = id.substringBeforeLast('/')
        return children(parent, find(parent))[id] ?: throw notFound()
    }

    private fun forget(id: String) {
        known.keys.removeAll { it == id || it.startsWith("$id/") }
    }

    private fun json(id: String, item: FileItem) = JSONObject()
        .put("id", id)
        .put("name", id.substringAfterLast('/'))
        .put("dir", item.isDir)
        .put("size", if (item.isDir) -1 else item.size)
        .put("modified", item.modified)

    override fun list(id: String): String = friendly {
        JSONArray(children(id, find(id)).map { json(it.key, it.value) }).toString()
    }

    override fun stat(id: String): String = friendly {
        val item = find(id)
        // The details may have changed in the meantime.
        json(id, if (picked.containsKey(id)) item else store.reload(item) ?: run {
            forget(id)
            find(id)
        }).toString()
    }

    /** Android silently chooses another name if there is already something with the same one. */
    private fun create(id: String, isDir: Boolean): FileItem {
        val parent = find(id.substringBeforeLast('/'))
        val name = id.substringAfterLast('/')
        val item = if (isDir) store.createDir(parent, name) else store.createFile(parent, name)

        if (store.reload(item)?.name.let { it != null && it != name }) {
            store.delete(item)
            throw FilesException(R.string.files_error_exists)
        }

        known[id] = item
        return item
    }

    override fun createDir(id: String) = friendly<Unit> { create(id, true) }

    override fun openRead(id: String): Long = friendly {
        store.openRead(find(id)).detachFd().toLong()
    }

    override fun create(id: String): Long = friendly {
        val item = create(id, false)
        try {
            store.openWrite(item).detachFd().toLong()
        } catch (e: Exception) {
            forget(id)
            store.delete(item)
            throw e
        }
    }

    override fun rename(id: String, name: String) = friendly {
        val item = find(id)
        val renamed = store.rename(item, name)
        forget(id)

        if (store.reload(renamed)?.name.let { it != null && it != name }) {
            store.rename(renamed, item.name)
            throw FilesException(R.string.files_error_exists)
        }

        known["${id.substringBeforeLast('/')}/$name"] = renamed
    }

    override fun delete(id: String) = friendly {
        store.delete(find(id))
        forget(id)
    }
}
