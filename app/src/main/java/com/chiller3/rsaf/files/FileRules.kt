/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import java.util.Locale

/** Rules about file names. There are no dependencies on Android or rclone here. */
object FileRules {
    private const val TEMP_PREFIX = ".mesdrives-"
    private const val TEMP_SUFFIX = ".part"

    // The shared storage and SD cards do not allow these.
    private const val INVALID_LOCAL_CHARS = "\"*/:<>?\\|"

    private val TEXT_EXTENSIONS = setOf(
        "bat", "c", "cfg", "conf", "cpp", "css", "csv", "go", "h", "htm", "html", "ini", "java",
        "js", "json", "kt", "log", "md", "properties", "py", "sh", "sql", "srt", "svg", "toml",
        "ts", "tsv", "txt", "vcf", "xml", "yaml", "yml",
    )

    fun extension(name: String): String {
        val index = name.lastIndexOf('.')
        // Hidden files do not have an extension.
        return if (index > 0) name.substring(index + 1).lowercase(Locale.ROOT) else ""
    }

    fun isText(name: String): Boolean = extension(name) in TEXT_EXTENSIONS

    fun isValidName(name: String): Boolean =
        name.isNotBlank()
                && name == name.trim()
                && name != "."
                && name != ".."
                && name.none { it == '/' || it.isISOControl() }

    fun isValidLocalName(name: String): Boolean =
        isValidName(name) && name.none { it in INVALID_LOCAL_CHARS }

    /** Replace what is allowed in clouds, but not on the device. */
    fun toLocalName(name: String): String =
        name.map { if (it in INVALID_LOCAL_CHARS || it.isISOControl()) '_' else it }
            .joinToString("")
            .trim()
            .ifEmpty { "_" }

    /** Files that are still being written get a different name until they are complete. */
    fun tempName(id: String): String = "$TEMP_PREFIX$id$TEMP_SUFFIX"

    fun isTempName(name: String): Boolean =
        name.startsWith(TEMP_PREFIX) && name.endsWith(TEMP_SUFFIX)

    /** Add a counter before the extension until the name is not [taken]. */
    fun uniqueName(name: String, isDir: Boolean, taken: (String) -> Boolean): String {
        if (!taken(name)) {
            return name
        }

        val index = if (isDir) -1 else name.lastIndexOf('.')
        val base = if (index > 0) name.substring(0, index) else name
        val suffix = if (index > 0) name.substring(index) else ""

        return generateSequence(1) { it + 1 }
            .map { "$base ($it)$suffix" }
            .first { !taken(it) }
    }
}
