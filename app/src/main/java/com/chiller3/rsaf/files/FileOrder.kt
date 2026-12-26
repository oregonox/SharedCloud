/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.ContentResolver
import android.content.Context
import android.icu.text.Collator
import android.icu.text.RuleBasedCollator
import android.net.Uri
import android.provider.MediaStore
import androidx.annotation.StringRes
import androidx.core.net.toFile
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.toException
import java.io.File

/** What files can be sorted by. The names are saved in the preferences. */
enum class FileSort(
    @param:StringRes val label: Int,
    @param:StringRes val ascending: Int,
    @param:StringRes val descending: Int,
    /** The direction that is useful most of the time. */
    val descendingFirst: Boolean,
) {
    NAME(R.string.files_sort_name, R.string.files_sort_az, R.string.files_sort_za, false),
    DATE(R.string.files_sort_modified, R.string.files_sort_oldest, R.string.files_sort_newest, true),
    CREATED(R.string.files_sort_created, R.string.files_sort_oldest, R.string.files_sort_newest, true),
    SIZE(R.string.files_sort_size, R.string.files_sort_smallest, R.string.files_sort_largest, true),
    TYPE(R.string.files_sort_type, R.string.files_sort_az, R.string.files_sort_za, false),
}

data class FileOrder(
    val sort: FileSort = FileSort.NAME,
    val descending: Boolean = sort.descendingFirst,
    val dirsFirst: Boolean = true,
) {
    @get:StringRes
    val direction: Int
        get() = if (descending) sort.descending else sort.ascending

    /** [created] is used for files that do not know when they were created. */
    fun comparator(created: Map<Uri, Long> = emptyMap()): Comparator<FileItem> {
        val collator = Collator.getInstance().apply {
            strength = Collator.SECONDARY
            // Photo 2 comes before Photo 10.
            (this as? RuleBasedCollator)?.numericCollation = true
        }
        val byName = Comparator<FileItem> { a, b -> collator.compare(a.name, b.name) }
            .thenBy { it.name }

        // What is unknown always comes last.
        fun by(value: (FileItem) -> Long?): Comparator<FileItem> =
            compareBy(nullsLast(if (descending) reverseOrder<Long>() else naturalOrder<Long>()), value)

        val order = when (sort) {
            FileSort.NAME -> if (descending) byName.reversed() else byName
            FileSort.DATE -> by { item -> item.modified.takeIf { it > 0 } }.then(byName)
            FileSort.CREATED -> by { item ->
                (created[item.uri] ?: item.modified).takeIf { it > 0 }
            }.then(byName)
            FileSort.SIZE -> by { item -> item.size.takeIf { it >= 0 } }.then(byName)
            FileSort.TYPE -> compareBy<FileItem> { it.isDir }
                .thenBy { if (it.isDir) "" else FileRules.extension(it.name) }
                .let { if (descending) it.reversed() else it }
                .then(byName)
        }

        return if (dirsFirst) compareByDescending<FileItem> { it.isDir }.then(order) else order
    }
}

fun sortFiles(
    items: List<FileItem>,
    order: FileOrder,
    showHidden: Boolean,
    created: Map<Uri, Long> = emptyMap(),
): List<FileItem> = items
    .filter { showHidden || !it.name.startsWith('.') }
    .sortedWith(order.comparator(created))

/** These are not part of the listings, because they need another request. */
object CreationDates {
    // This exists in all Android versions, unlike the constant.
    private const val DATE_TAKEN = "datetaken"

    /** Files are missing if nobody knows when they were created. */
    fun list(context: Context, dir: FileItem): Map<Uri, Long> = when {
        CloudStore.isCloud(dir) -> listCloud(dir)
        dir.uri.scheme == ContentResolver.SCHEME_FILE -> listPhone(context, dir.uri.toFile())
        else -> emptyMap()
    }

    private fun listCloud(dir: FileItem): Map<Uri, Long> {
        val error = RbError()
        val entries = Rcbridge.rbDocListCreated(CloudStore.doc(dir), error)
            ?: throw error.toException("rbDocListCreated")

        return (0 until entries.size()).associate {
            val entry = entries.get(it)
            CloudStore.uri(entry.doc) to entry.time
        }
    }

    // File systems do not tell apps when a file was created, but Android remembers when it has
    // first seen it and also reads when a photo was taken.
    private fun listPhone(context: Context, dir: File): Map<Uri, Long> {
        @Suppress("DEPRECATION")
        val data = MediaStore.MediaColumns.DATA
        val prefix = dir.path.trimEnd('/')
            .replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")

        val cursor = context.contentResolver.query(
            MediaStore.Files.getContentUri("external"),
            arrayOf(data, MediaStore.MediaColumns.DATE_ADDED, DATE_TAKEN),
            "$data LIKE ? ESCAPE '\\' AND $data NOT LIKE ? ESCAPE '\\'",
            arrayOf("$prefix/%", "$prefix/%/%"),
            null,
        ) ?: return emptyMap()

        return cursor.use {
            buildMap {
                while (it.moveToNext()) {
                    val path = it.getString(0) ?: continue
                    val taken = it.getLong(2)
                    val created = if (taken > 0) taken else it.getLong(1) * 1000
                    if (created > 0) {
                        put(Uri.fromFile(File(path)), created)
                    }
                }
            }
        }
    }
}
