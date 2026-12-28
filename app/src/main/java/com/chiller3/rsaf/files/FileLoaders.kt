/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.graphics.Point
import android.media.ThumbnailUtils
import android.os.Build
import android.provider.DocumentsContract
import android.util.Log
import android.util.LruCache
import android.util.Size
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.core.net.toFile
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.FileInputStream
import java.io.FileNotFoundException
import java.io.InputStream
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.Charset

object ImageLoader {
    private const val MAX_DIMENSION = 2560
    private const val MAX_THUMBNAIL_DIMENSION = 512

    private fun decode(
        context: Context,
        item: FileItem,
        maxDimension: Int,
        readable: Boolean = false,
    ): Bitmap {
        val source = if (FileStore.of(context, item.uri) is PhoneStore) {
            ImageDecoder.createSource(item.uri.toFile())
        } else {
            ImageDecoder.createSource(context.contentResolver, item.uri)
        }

        return ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
            val largest = maxOf(info.size.width, info.size.height)
            decoder.setTargetSampleSize(maxOf(1, largest / maxDimension))
            if (readable) {
                decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            }
        }
    }

    suspend fun load(context: Context, item: FileItem): ImageBitmap = withContext(Dispatchers.IO) {
        decode(context, item, MAX_DIMENSION).asImageBitmap()
    }

    private val TAG = ImageLoader::class.java.simpleName

    private val thumbnails = LruCache<FileItem, ImageBitmap>(200)
    // Every thumbnail of a cloud needs to be downloaded, so don't load everything at once.
    private val thumbnailDispatcher = Dispatchers.IO.limitedParallelism(4)

    fun hasThumbnail(item: FileItem): Boolean =
        item.isImage || (item.mimeType.startsWith("video/") && item.uri.scheme == "file")

    fun cachedThumbnail(item: FileItem): ImageBitmap? = thumbnails.get(item)

    /** Returns null if there is no thumbnail. */
    suspend fun loadThumbnail(context: Context, item: FileItem, size: Int): ImageBitmap? =
        withContext(thumbnailDispatcher) {
            try {
                thumbnail(context, item, size)?.asImageBitmap()?.also { thumbnails.put(item, it) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                Log.d(TAG, "No thumbnail available", e)
                null
            }
        }

    private fun thumbnail(
        context: Context,
        item: FileItem,
        size: Int,
        readable: Boolean = false,
    ): Bitmap? = if (FileStore.of(context, item.uri) !is PhoneStore) {
        DocumentsContract.getDocumentThumbnail(
            context.contentResolver, item.uri, Point(size, size), null)
    } else if (item.isImage) {
        decode(context, item, size, readable)
    } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
        ThumbnailUtils.createVideoThumbnail(item.uri.toFile(), Size(size, size), null)
    } else {
        null
    }

    /** Load a picture that can be converted. This blocks. Returns null if there is none. */
    fun loadPicture(context: Context, item: FileItem, size: Int): Bitmap? =
        if (size > MAX_THUMBNAIL_DIMENSION) {
            decode(context, item, size, true)
        } else {
            thumbnail(context, item, size, true)
        }
}

object TextLoader {
    const val MAX_SIZE = 1024 * 1024

    private fun open(context: Context, item: FileItem): InputStream =
        if (FileStore.of(context, item.uri) is PhoneStore) {
            FileInputStream(item.uri.toFile())
        } else {
            context.contentResolver.openInputStream(item.uri) ?: throw FileNotFoundException()
        }

    fun decode(data: ByteArray): String = try {
        // Unlike String(), this fails if the data is not valid.
        Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(data)).toString()
    } catch (_: CharacterCodingException) {
        String(data, Charset.forName("windows-1252"))
    }.removePrefix("\uFEFF")

    /** Load the lines of a file. Only the beginning is loaded if it is too large. */
    suspend fun load(context: Context, item: FileItem): List<String> =
        withContext(Dispatchers.IO) {
            val data = open(context, item).use { input ->
                val buffer = ByteArray(MAX_SIZE)
                var size = 0
                while (size < buffer.size) {
                    val n = input.read(buffer, size, buffer.size - size)
                    if (n < 0) {
                        break
                    }
                    size += n
                }
                buffer.copyOf(size)
            }

            decode(data).lines()
        }
}
