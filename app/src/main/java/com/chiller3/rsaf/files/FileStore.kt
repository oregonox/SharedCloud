/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.ContentResolver
import android.content.Context
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.OpenableColumns
import android.system.OsConstants
import android.webkit.MimeTypeMap
import androidx.annotation.StringRes
import androidx.core.net.toFile
import androidx.core.net.toUri
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.toException
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException
import java.util.UUID

/** An error that already has a clear message. */
class FilesException(@param:StringRes val messageId: Int, cause: Throwable? = null) :
    IOException(cause)

/** A file or a folder in any store. The size is negative if it is unknown. */
data class FileItem(
    val uri: Uri,
    val name: String,
    val isDir: Boolean,
    val size: Long = -1,
    val modified: Long = 0,
) {
    companion object {
        const val MIME_TYPE_BINARY = "application/octet-stream"
    }

    val mimeType: String
        get() = MimeTypeMap.getSingleton().getMimeTypeFromExtension(FileRules.extension(name))
            ?: MIME_TYPE_BINARY

    val isImage: Boolean
        get() = !isDir && mimeType.startsWith("image/") && !FileRules.isText(name)

    val isText: Boolean
        get() = !isDir && FileRules.isText(name)

    /** Whether this is somewhere in a folder. */
    fun isInside(dir: FileItem): Boolean {
        if (!dir.isDir || uri.scheme != dir.uri.scheme || uri.authority != dir.uri.authority) {
            return false
        }

        fun path(uri: Uri) = if (uri.scheme == ContentResolver.SCHEME_FILE) {
            uri.path!!
        } else {
            DocumentsContract.getDocumentId(uri)
        }

        val parent = path(dir.uri).trimEnd('/')
        return path(uri).startsWith(if (parent.endsWith(':')) parent else "$parent/")
                && uri != dir.uri
    }
}

/** A place that contains files. All functions block and throw exceptions on failure. */
sealed interface FileStore {
    companion object {
        fun of(context: Context, uri: Uri): FileStore = when {
            uri.scheme == ContentResolver.SCHEME_FILE -> PhoneStore
            uri.authority == BuildConfig.DOCUMENTS_AUTHORITY -> CloudStore
            else -> DocumentStore(context.contentResolver)
        }
    }

    fun list(dir: FileItem): List<FileItem>

    /** The caller must ensure that the name does not exist yet. */
    fun createDir(parent: FileItem, name: String): FileItem

    /** The caller must ensure that the name does not exist yet. */
    fun rename(item: FileItem, name: String): FileItem

    /** Delete a file or a folder with everything in it. */
    fun delete(item: FileItem)

    fun isValidName(name: String): Boolean
}

/** A store that gives direct access to the contents of its files. */
sealed interface LocalStore : FileStore {
    fun createFile(parent: FileItem, name: String): FileItem

    fun openRead(item: FileItem): ParcelFileDescriptor

    fun openWrite(item: FileItem): ParcelFileDescriptor

    fun setModified(item: FileItem, modified: Long) {}

    fun tempName(): String = FileRules.tempName(UUID.randomUUID().toString())

    override fun isValidName(name: String): Boolean = FileRules.isValidLocalName(name)
}

/** The shared storage of the device, which requires access to all files. */
object PhoneStore : LocalStore {
    fun item(file: File) = file.isDirectory.let { isDir ->
        FileItem(
            uri = file.toUri(),
            name = file.name,
            isDir = isDir,
            size = if (isDir) -1 else file.length(),
            modified = file.lastModified(),
        )
    }

    override fun list(dir: FileItem): List<FileItem> =
        dir.uri.toFile().listFiles()?.map(::item)
            ?: throw FilesException(R.string.files_error_no_access)

    override fun createDir(parent: FileItem, name: String): FileItem {
        val file = File(parent.uri.toFile(), name)
        if (!file.mkdir()) {
            throw FilesException(R.string.files_error_no_access)
        }
        return item(file)
    }

    override fun createFile(parent: FileItem, name: String): FileItem {
        val file = File(parent.uri.toFile(), name)
        if (!file.createNewFile()) {
            throw FileAlreadyExistsException(file)
        }
        return item(file)
    }

    override fun rename(item: FileItem, name: String): FileItem {
        val file = item.uri.toFile()
        return item(moveTo(file, File(file.parentFile, name)))
    }

    private fun moveTo(source: File, target: File): File {
        if (!source.renameTo(target)) {
            throw FilesException(R.string.files_error_no_access)
        }
        return target
    }

    /** Move within the same volume. This throws if that's not possible. */
    fun move(item: FileItem, parent: FileItem, name: String) {
        moveTo(item.uri.toFile(), File(parent.uri.toFile(), name))
    }

    override fun delete(item: FileItem) {
        if (!item.uri.toFile().deleteRecursively()) {
            throw FilesException(R.string.files_error_no_access)
        }
    }

    override fun openRead(item: FileItem): ParcelFileDescriptor =
        ParcelFileDescriptor.open(item.uri.toFile(), ParcelFileDescriptor.MODE_READ_ONLY)

    override fun openWrite(item: FileItem): ParcelFileDescriptor = ParcelFileDescriptor.open(
        item.uri.toFile(),
        ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE,
    )

    override fun setModified(item: FileItem, modified: Long) {
        // This is not important enough for failing.
        item.uri.toFile().setLastModified(modified)
    }
}

/** Folders that the user has chosen in Android's folder picker. */
class DocumentStore(private val resolver: ContentResolver) : LocalStore {
    companion object {
        private val PROJECTION = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE,
            Document.COLUMN_SIZE,
            Document.COLUMN_LAST_MODIFIED,
        )

        fun rootUri(treeUri: Uri): Uri = DocumentsContract.buildDocumentUriUsingTree(
            treeUri, DocumentsContract.getTreeDocumentId(treeUri))
    }

    override fun list(dir: FileItem): List<FileItem> {
        val uri = DocumentsContract.buildChildDocumentsUriUsingTree(
            dir.uri, DocumentsContract.getDocumentId(dir.uri))

        val cursor = resolver.query(uri, PROJECTION, null, null, null)
            ?: throw FilesException(R.string.files_error_no_access)

        return cursor.use {
            buildList {
                while (it.moveToNext()) {
                    val name = it.getString(1) ?: continue
                    val isDir = it.getString(2) == Document.MIME_TYPE_DIR

                    add(FileItem(
                        uri = DocumentsContract.buildDocumentUriUsingTree(
                            dir.uri, it.getString(0)),
                        name = name,
                        isDir = isDir,
                        size = if (isDir || it.isNull(3)) -1 else it.getLong(3),
                        modified = if (it.isNull(4)) 0 else it.getLong(4),
                    ))
                }
            }
        }
    }

    private fun create(parent: FileItem, name: String, isDir: Boolean): FileItem {
        // With any other type, Android may add a file extension.
        val type = if (isDir) Document.MIME_TYPE_DIR else FileItem.MIME_TYPE_BINARY
        val uri = DocumentsContract.createDocument(resolver, parent.uri, type, name)
            ?: throw FilesException(R.string.files_error_no_access)

        return FileItem(uri, name, isDir)
    }

    override fun createDir(parent: FileItem, name: String): FileItem = create(parent, name, true)

    override fun createFile(parent: FileItem, name: String): FileItem = create(parent, name, false)

    override fun rename(item: FileItem, name: String): FileItem {
        // This returns null if the URI does not change.
        val uri = DocumentsContract.renameDocument(resolver, item.uri, name) ?: item.uri
        return item.copy(uri = uri, name = name)
    }

    override fun delete(item: FileItem) {
        if (!DocumentsContract.deleteDocument(resolver, item.uri)) {
            throw FilesException(R.string.files_error_no_access)
        }
    }

    override fun openRead(item: FileItem): ParcelFileDescriptor =
        resolver.openFileDescriptor(item.uri, "r") ?: throw FileNotFoundException()

    override fun openWrite(item: FileItem): ParcelFileDescriptor =
        resolver.openFileDescriptor(item.uri, "wt") ?: throw FileNotFoundException()

    /** Get the current details of a file or null if it does not exist anymore. */
    fun reload(item: FileItem): FileItem? = try {
        resolver.query(item.uri, PROJECTION, null, null, null)?.use {
            if (it.moveToFirst()) {
                item.copy(
                    name = it.getString(1) ?: item.name,
                    size = if (item.isDir || it.isNull(3)) -1 else it.getLong(3),
                    modified = if (it.isNull(4)) 0 else it.getLong(4),
                )
            } else {
                null
            }
        }
    } catch (_: FileNotFoundException) {
        null
    } catch (_: IllegalArgumentException) {
        // This is how Android reports files that don't exist.
        null
    }

    /** Get the details of a file that the user has chosen in Android's file picker. */
    fun openable(uri: Uri): FileItem {
        val projection = arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)

        return resolver.query(uri, projection, null, null, null)?.use {
            if (!it.moveToFirst()) {
                return@use null
            }

            FileItem(
                uri = uri,
                name = it.getString(0) ?: return@use null,
                isDir = false,
                size = if (it.isNull(1)) -1 else it.getLong(1),
                modified = System.currentTimeMillis(),
            )
        } ?: throw FilesException(R.string.files_error_no_access)
    }
}

/** The configured remotes, including the encrypted folders. */
object CloudStore : FileStore {
    fun uri(doc: String): Uri =
        DocumentsContract.buildDocumentUri(BuildConfig.DOCUMENTS_AUTHORITY, doc)

    fun root(remote: String) = FileItem(uri("$remote:"), remote, true)

    fun isCloud(item: FileItem): Boolean = item.uri.authority == BuildConfig.DOCUMENTS_AUTHORITY

    fun isRoot(item: FileItem): Boolean = isCloud(item) && doc(item).endsWith(':')

    fun doc(item: FileItem): String = DocumentsContract.getDocumentId(item.uri)

    fun remote(item: FileItem): String = doc(item).substringBefore(':')

    fun childDoc(parent: FileItem, name: String): String = Rcbridge.rbPathJoin(doc(parent), name)

    private fun parentDoc(doc: String): String {
        val error = RbError()
        return Rcbridge.rbPathSplit(doc, error)?.parentDoc
            ?: throw error.toException("rbPathSplit")
    }

    override fun list(dir: FileItem): List<FileItem> {
        val error = RbError()
        val entries = Rcbridge.rbDocListDir(doc(dir), error)
            ?: throw error.toException("rbDocListDir")

        return (0 until entries.size()).map {
            val entry = entries.get(it)
            val isDir = OsConstants.S_ISDIR(entry.mode.toInt())

            FileItem(
                uri = uri(entry.doc),
                name = entry.name,
                isDir = isDir,
                size = if (isDir) -1 else entry.size,
                modified = entry.modTime,
            )
        }
    }

    /** Make sure that the next listing includes changes that were not made by the VFS. */
    fun forget(dir: FileItem) = Rcbridge.rbDocForgetDir(doc(dir))

    override fun createDir(parent: FileItem, name: String): FileItem {
        val doc = childDoc(parent, name)
        val error = RbError()
        if (!Rcbridge.rbDocMkdir(doc, 0b111_111_111, error)) {
            throw error.toException("rbDocMkdir")
        }
        return FileItem(uri(doc), name, true)
    }

    override fun rename(item: FileItem, name: String): FileItem {
        val source = doc(item)
        val target = Rcbridge.rbPathJoin(parentDoc(source), name)
        val error = RbError()
        if (!Rcbridge.rbDocRename(source, target, error)) {
            throw error.toException("rbDocRename")
        }
        return item.copy(uri = uri(target), name = name)
    }

    override fun delete(item: FileItem) {
        val error = RbError()
        if (!Rcbridge.rbDocRemove(doc(item), true, error)
            && error.code.toInt() != OsConstants.ENOENT) {
            throw error.toException("rbDocRemove")
        }
    }

    override fun isValidName(name: String): Boolean = FileRules.isValidName(name)
}
