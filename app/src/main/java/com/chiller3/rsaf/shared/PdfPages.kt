/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.pdf.PdfRenderer
import android.graphics.pdf.RenderParams
import android.os.Build
import android.os.ParcelFileDescriptor
import java.io.File
import java.io.IOException

/**
 * Draws the pages of PDF files with what is part of Android. It can only be used by one thread at
 * the same time.
 */
class PdfPages {
    companion object {
        private const val MAX_PIXELS = 16_000_000
        private const val JPEG_QUALITY = 88
        // One for every document that is part of the one that is being edited.
        private const val MAX_OPEN = 4
    }

    data class Info(val count: Int, val width: Int, val height: Int)

    // The one that was used last is at the end.
    private val renderers = LinkedHashMap<String, PdfRenderer>()

    private fun open(path: String): PdfRenderer {
        val renderer = renderers.remove(path) ?: try {
            // This closes the file, even if it fails.
            PdfRenderer(ParcelFileDescriptor.open(
                File(path), ParcelFileDescriptor.MODE_READ_ONLY))
        } catch (e: SecurityException) {
            throw IOException("PDF needs a password", e)
        }
        renderers[path] = renderer
        if (renderers.size > MAX_OPEN) {
            renderers.remove(renderers.keys.first())?.close()
        }
        return renderer
    }

    @Synchronized
    fun info(path: String): Info {
        val renderer = open(path)
        if (renderer.pageCount == 0) {
            throw IOException("PDF has no pages")
        }
        return renderer.openPage(0).use { Info(renderer.pageCount, it.width, it.height) }
    }

    @Synchronized
    fun draw(path: String, index: Int, width: Int, target: File) {
        open(path).openPage(index).use { page ->
            var scale = width.toDouble() / page.width
            val pixels = scale * scale * page.width * page.height
            if (pixels > MAX_PIXELS) {
                scale *= Math.sqrt(MAX_PIXELS / pixels)
            }

            val bitmap = Bitmap.createBitmap(
                (page.width * scale).toInt().coerceAtLeast(1),
                (page.height * scale).toInt().coerceAtLeast(1),
                Bitmap.Config.ARGB_8888,
            )
            try {
                // Pages don't have a background.
                bitmap.eraseColor(Color.WHITE)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.VANILLA_ICE_CREAM) {
                    val params = RenderParams.Builder(RenderParams.RENDER_MODE_FOR_DISPLAY)
                        .setRenderFlags(RenderParams.FLAG_RENDER_HIGHLIGHT_ANNOTATIONS or
                                RenderParams.FLAG_RENDER_TEXT_ANNOTATIONS)
                        .build()
                    page.render(bitmap, null, null, params)
                } else {
                    page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                }
                target.outputStream().use {
                    bitmap.compress(Bitmap.CompressFormat.JPEG, JPEG_QUALITY, it)
                }
            } finally {
                bitmap.recycle()
            }
        }
    }

    /** The files can be deleted afterwards. */
    @Synchronized
    fun close() {
        renderers.values.forEach(PdfRenderer::close)
        renderers.clear()
    }
}
