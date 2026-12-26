/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.Context
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.system.Os
import android.net.Uri
import android.util.Log
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.toException
import com.chiller3.rsaf.rclone.VfsCache
import com.chiller3.rsaf.setup.toFriendlyString
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.util.Locale

/** What to do with files that already exist in the target folder. */
enum class Conflict {
    KEEP_BOTH,
    REPLACE,
    SKIP,
}

data class TransferRequest(
    val sources: List<FileItem>,
    /** The folders that contain the sources, if known. */
    val sourceParents: Set<FileItem>,
    val target: FileItem,
    val move: Boolean,
    val conflict: Conflict,
)

data class TransferFailure(val name: String, val message: String)

data class TransferResult(
    val files: Int,
    val skipped: Int,
    val failures: List<TransferFailure>,
    val cancelled: Boolean,
)

data class TransferProgress(
    val name: String,
    val files: Int,
    val totalFiles: Int,
    val bytes: Long,
    val totalBytes: Long,
) {
    /** Empty files don't have any bytes, so fall back to counting the files. */
    val permille: Int
        get() = when {
            totalBytes > 0 -> bytes * 1000 / totalBytes
            totalFiles > 0 -> files * 1000L / totalFiles
            else -> 0
        }.toInt().coerceIn(0, 1000)
}

fun Throwable.toFilesString(context: Context): String = when (this) {
    is FilesException -> context.getString(messageId)
    else -> toFriendlyString(context)
}

/**
 * Copies or moves files between any stores.
 *
 * When moving, a source is only deleted once its copy is complete and verified. Folders are only
 * deleted if there is nothing left in them.
 */
class FileTransfer(private val context: Context, private val request: TransferRequest) {
    companion object {
        private val TAG = FileTransfer::class.java.simpleName

        private const val BUFFER_SIZE = 256 * 1024
    }

    private class CancelledException : Exception()

    private class Node(val item: FileItem, val children: List<Node>)

    private val targetStore = FileStore.of(context, request.target.uri)
    private val transfer = Rcbridge.rbNewTransfer()

    @Volatile
    private var cancelled = false

    // Only written by the thread that runs the transfer.
    @Volatile
    private var currentName = ""
    @Volatile
    private var currentSize = 0L
    @Volatile
    private var currentLocalBytes = 0L
    @Volatile
    private var transferStart = 0L
    @Volatile
    private var doneBytes = 0L
    @Volatile
    private var totalBytes = 0L
    @Volatile
    private var doneFiles = 0
    @Volatile
    private var totalFiles = 0

    private var copiedFiles = 0
    private var skippedFiles = 0
    private val failures = mutableListOf<TransferFailure>()
    // The sources can be in different folders and have the same name. They must never replace each
    // other.
    private val written = hashSetOf<Uri>()

    val progress: TransferProgress
        get() {
            // Failed attempts are counted too, so this has to be limited.
            val current = (transfer.bytes() - transferStart + currentLocalBytes)
                .coerceIn(0, maxOf(currentSize, 0))

            return TransferProgress(
                name = currentName,
                files = doneFiles,
                totalFiles = totalFiles,
                bytes = doneBytes + current,
                totalBytes = totalBytes,
            )
        }

    /** This can be called from any thread. */
    fun cancel() {
        cancelled = true
        transfer.cancel()
    }

    private fun checkCancelled() {
        if (cancelled) {
            throw CancelledException()
        }
    }

    private fun fail(item: FileItem, e: Exception) {
        // Cancelling makes the current operation fail.
        checkCancelled()

        Log.w(TAG, "Failed to transfer a file", e)
        failures.add(TransferFailure(item.name, e.toFilesString(context)))
    }

    /** Run the whole transfer. Problems with a file do not prevent the other ones from working. */
    fun run(): TransferResult {
        try {
            val existing = try {
                TargetNames(targetStore, targetStore.list(request.target))
            } catch (e: Exception) {
                for (source in request.sources) {
                    fail(source, e)
                }
                return result()
            }

            checkSourceReady()

            val nodes = request.sources.mapNotNull { source ->
                checkCancelled()

                try {
                    if (request.move && moveDirectly(source, existing)) {
                        null
                    } else {
                        plan(source)
                    }
                } catch (e: CancelledException) {
                    throw e
                } catch (e: Exception) {
                    fail(source, e)
                    null
                }
            }

            for (node in nodes) {
                transferNode(node, request.target, existing)
            }
        } catch (_: CancelledException) {
            Log.d(TAG, "Transfer was cancelled")
        } catch (e: FilesException) {
            failures.add(TransferFailure("", e.toFilesString(context)))
        } finally {
            transfer.cancel()
            refreshListings()
        }

        return result()
    }

    private fun result() = TransferResult(copiedFiles, skippedFiles, failures.toList(), cancelled)

    /**
     * Files that were changed by another app may still be uploading. They would be transferred in
     * their old version, which would then be the only one left when moving.
     */
    private fun checkSourceReady() {
        val busy = request.sources
            .filter { FileStore.of(context, it.uri) is CloudStore }
            .map { CloudStore.remote(it) }
            .distinct()
            .any { VfsCache.hasOngoingUploads(it) }

        if (busy) {
            throw FilesException(R.string.files_error_uploading)
        }
    }

    private fun plan(item: FileItem): Node {
        checkCancelled()
        currentName = item.name

        if (!item.isDir) {
            totalFiles += 1
            totalBytes += maxOf(item.size, 0)
            return Node(item, emptyList())
        }

        return Node(item, FileStore.of(context, item.uri).list(item).map(::plan))
    }

    private fun targetName(item: FileItem, existing: TargetNames): String {
        val name = existing.localName(item.name)

        return if (request.conflict == Conflict.KEEP_BOTH
                || existing.find(name)?.uri in written) {
            existing.unique(name, item.isDir)
        } else {
            name
        }
    }

    /** Move without copying the contents. Returns false if that is not possible. */
    private fun moveDirectly(source: FileItem, existing: TargetNames): Boolean {
        val sourceStore = FileStore.of(context, source.uri)
        val name = existing.localName(source.name)

        if (sourceStore != targetStore || request.sourceParents.any { it.uri == request.target.uri }) {
            return false
        }
        val targetName = if (request.conflict == Conflict.KEEP_BOTH) {
            existing.unique(name, source.isDir)
        } else if (existing.find(name) == null) {
            name
        } else {
            return false
        }

        currentName = source.name

        when (sourceStore) {
            is PhoneStore -> try {
                PhoneStore.move(source, request.target, targetName)
            } catch (_: IOException) {
                // It's on another volume, like an SD card.
                return false
            }
            is CloudStore -> {
                if (CloudStore.remote(source) != CloudStore.remote(request.target)) {
                    return false
                }

                val error = RbError()
                val target = CloudStore.childDoc(request.target, targetName)
                if (!transfer.move(CloudStore.doc(source), target, error)) {
                    throw error.toException("RbTransfer.move")
                }
            }
            is DocumentStore -> return false
        }

        existing.add(source.copy(name = targetName))
        written += source.uri
        copiedFiles += 1
        return true
    }

    /** Returns whether everything was transferred. */
    private fun transferNode(node: Node, parent: FileItem, existing: TargetNames): Boolean {
        checkCancelled()

        val item = node.item
        currentName = item.name

        return try {
            if (item.isDir) {
                transferDir(node, parent, existing)
            } else {
                transferFile(item, parent, existing)
            }
        } catch (e: CancelledException) {
            throw e
        } catch (e: Exception) {
            fail(item, e)
            false
        } finally {
            if (!item.isDir) {
                currentSize = 0
                currentLocalBytes = 0
                transferStart = transfer.bytes()
                doneBytes += maxOf(item.size, 0)
                doneFiles += 1
            }
        }
    }

    private fun transferDir(node: Node, parent: FileItem, existing: TargetNames): Boolean {
        val name = targetName(node.item, existing)
        val conflicting = existing.find(name)
        val [target, children] = if (conflicting == null) {
            val dir = targetStore.createDir(parent, name)
            existing.add(dir)
            written += dir.uri
            dir to TargetNames(targetStore, emptyList())
        } else if (conflicting.isDir) {
            conflicting to TargetNames(targetStore, targetStore.list(conflicting))
        } else {
            throw FilesException(R.string.files_error_type_conflict)
        }

        var complete = true
        for (child in node.children) {
            complete = transferNode(child, target, children) && complete
        }

        forget(target)

        if (request.move && complete) {
            val sourceStore = FileStore.of(context, node.item.uri)
            if (sourceStore is CloudStore) {
                CloudStore.forget(node.item)
            }

            // Something may have been added in the meantime.
            if (sourceStore.list(node.item).isEmpty()) {
                sourceStore.delete(node.item)
            } else {
                complete = false
            }
        }

        return complete
    }

    private fun transferFile(item: FileItem, parent: FileItem, existing: TargetNames): Boolean {
        val name = targetName(item, existing)
        val conflicting = existing.find(name)
        if (conflicting != null) {
            if (request.conflict == Conflict.SKIP) {
                skippedFiles += 1
                return false
            } else if (conflicting.isDir) {
                throw FilesException(R.string.files_error_type_conflict)
            } else if (conflicting.uri == item.uri) {
                throw FilesException(R.string.files_error_same_file)
            }
        }

        transferStart = transfer.bytes()
        currentSize = item.size

        val sourceStore = FileStore.of(context, item.uri)
        val result = when (targetStore) {
            is CloudStore -> {
                // Keep the exact name of the file that is replaced.
                val doc = CloudStore.childDoc(parent, name)

                if (sourceStore is LocalStore) {
                    upload(sourceStore, item, doc)
                } else {
                    copy(CloudStore.doc(item), doc)
                }
                FileItem(CloudStore.uri(doc), name, false)
            }
            is LocalStore -> save(sourceStore, item, targetStore, parent, name, conflicting)
        }
        existing.add(result)
        written += result.uri

        copiedFiles += 1

        if (request.move) {
            sourceStore.delete(item)
        }

        return true
    }

    private fun upload(sourceStore: LocalStore, item: FileItem, doc: String) {
        val fd = sourceStore.openRead(item)
        val size = fd.statSize
        val error = RbError()

        // The file descriptor is closed by the function.
        if (!transfer.upload(fd.detachFd().toLong(), doc, size, item.modified, error)) {
            throw error.toException("RbTransfer.upload")
        }
    }

    private fun copy(sourceDoc: String, targetDoc: String) {
        val error = RbError()
        if (!transfer.copy(sourceDoc, targetDoc, error)) {
            throw error.toException("RbTransfer.copy")
        }
    }

    /**
     * Save to the device. This uses a temporary name, so there is never an incomplete file with the
     * final name, and a file that is replaced is only deleted once the new one is complete.
     */
    private fun save(
        sourceStore: FileStore,
        item: FileItem,
        store: LocalStore,
        parent: FileItem,
        name: String,
        replaced: FileItem?,
    ): FileItem {
        val temp = store.createFile(parent, store.tempName())

        try {
            when (sourceStore) {
                is CloudStore -> {
                    val fd = store.openWrite(temp).detachFd().toLong()
                    val error = RbError()

                    // The file descriptor is closed by the function.
                    if (!transfer.download(CloudStore.doc(item), fd, error)) {
                        throw error.toException("RbTransfer.download")
                    }
                }
                is LocalStore -> sourceStore.openRead(item).use { source ->
                    if (replaced != null && isSameFile(source, store, replaced)) {
                        throw FilesException(R.string.files_error_same_file)
                    }

                    store.openWrite(temp).use { target ->
                        copyLocal(source, target)
                    }
                }
            }
            checkCancelled()

            // The old file is still there if anything goes wrong.
            val backup = replaced?.let { store.rename(it, store.tempName()) }
            val saved = try {
                store.rename(temp, name)
            } catch (e: Exception) {
                backup?.let { store.rename(it, replaced.name) }
                throw e
            }
            backup?.let(store::delete)

            if (item.modified > 0) {
                store.setModified(saved, item.modified)
            }
            return saved
        } catch (e: Exception) {
            try {
                store.delete(temp)
            } catch (e: Exception) {
                Log.w(TAG, "Failed to delete temporary file", e)
            }
            throw e
        }
    }

    /** The same file can be reachable through the whole storage and through a chosen folder. */
    private fun isSameFile(
        source: ParcelFileDescriptor,
        store: LocalStore,
        other: FileItem,
    ): Boolean = store.openRead(other).use {
        val a = Os.fstat(source.fileDescriptor)
        val b = Os.fstat(it.fileDescriptor)
        a.st_dev == b.st_dev && a.st_ino == b.st_ino
    }

    private fun copyLocal(source: ParcelFileDescriptor, target: ParcelFileDescriptor) {
        val size = source.statSize
        val buffer = ByteArray(BUFFER_SIZE)
        var copied = 0L

        FileInputStream(source.fileDescriptor).use { input ->
            FileOutputStream(target.fileDescriptor).use { output ->
                while (true) {
                    checkCancelled()

                    val n = input.read(buffer)
                    if (n < 0) {
                        break
                    }
                    output.write(buffer, 0, n)
                    copied += n
                    currentLocalBytes = copied
                }

                if (size >= 0 && copied != size) {
                    throw IOException("Expected $size bytes, but received $copied")
                }

                // Some errors, like a full disk, may only be reported here.
                output.fd.sync()
            }
        }
    }

    private fun forget(dir: FileItem) {
        if (FileStore.of(context, dir.uri) is CloudStore) {
            CloudStore.forget(dir)

            // Let other file managers know.
            context.contentResolver.notifyChange(
                DocumentsContract.buildChildDocumentsUri(
                    BuildConfig.DOCUMENTS_AUTHORITY,
                    CloudStore.doc(dir),
                ),
                null,
            )
        }
    }

    private fun refreshListings() {
        forget(request.target)
        request.sourceParents.forEach(::forget)
    }

    /** What exists in a target folder. */
    private class TargetNames(private val store: FileStore, items: List<FileItem>) {
        // Clouds distinguish between uppercase and lowercase, but the device does not.
        private val items = items.associateByTo(mutableMapOf()) { key(it.name) }

        private fun key(name: String) =
            if (store is LocalStore) name.lowercase(Locale.ROOT) else name

        fun localName(name: String): String =
            if (store is LocalStore) FileRules.toLocalName(name) else name

        fun find(name: String): FileItem? = items[key(name)]

        fun unique(name: String, isDir: Boolean): String =
            FileRules.uniqueName(name, isDir) { key(it) in items }

        fun add(item: FileItem) {
            items[key(item.name)] = item
        }
    }
}
