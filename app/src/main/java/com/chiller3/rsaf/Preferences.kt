/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.content.Context
import android.content.SharedPreferences.OnSharedPreferenceChangeListener
import androidx.core.content.edit
import androidx.preference.PreferenceManager
import com.chiller3.rsaf.files.FileOrder
import com.chiller3.rsaf.files.FileSort
import kotlin.math.max

class Preferences(private val context: Context) {
    companion object {
        // Keep in the same order as the helper functions below.
        const val PREF_DEBUG_MODE = "debug_mode"
        private const val PREF_ADD_FILE_EXTENSION = "add_file_extension"
        const val PREF_PRETEND_LOCAL = "pretend_local"
        private const val PREF_REQUIRE_AUTH = "require_auth"
        private const val PREF_INACTIVITY_TIMEOUT = "inactivity_timeout"
        private const val PREF_ALLOW_BACKUP = "allow_backup"
        const val PREF_VERBOSE_RCLONE_LOGS = "verbose_rclone_logs"
        private const val PREF_CLASSIC_FILES = "classic_files"
        private const val PREF_FILES_SORT = "files_sort"
        private const val PREF_FILES_SORT_DESCENDING = "files_sort_descending"
        private const val PREF_FILES_SORT_DIRS_FIRST = "files_sort_dirs_first"
        private const val PREF_FILES_SHOW_HIDDEN = "files_show_hidden"
        private const val PREF_FILES_PHONE_HINT_HIDDEN = "files_phone_hint_hidden"
        private const val PREF_COMMON_HINT_HIDDEN = "common_hint_hidden"
        private const val PREF_COMMON_WIFI_ONLY = "common_wifi_only"
        private const val PREF_COMMON_DIRTY = "common_dirty"
        private const val PREF_COMMON_LAST_RUN = "common_last_run"
        private const val PREF_COMMON_TIMES_SHARED = "common_times_shared"
        private const val PREF_COMMON_SUCCESS_PREFIX = "common_success:"
        private const val PREF_COMMON_ERROR_PREFIX = "common_error:"
        private const val PREF_NEXT_NOTIFICATION_ID = "next_notification_id"

        // This needs to be large enough to account for activity transitions, where the lock state
        // will briefly become inactive. We also need to make sure it's high enough that the user
        // can't lock themselves out.
        const val MIN_INACTIVITY_TIMEOUT = 15

        // Files are browsed from the system file manager, during which the app is inactive.
        const val DEFAULT_INACTIVITY_TIMEOUT = 300
    }

    private val prefs = PreferenceManager.getDefaultSharedPreferences(context)

    fun registerListener(listener: OnSharedPreferenceChangeListener) {
        prefs.registerOnSharedPreferenceChangeListener(listener)
    }

    fun unregisterListener(listener: OnSharedPreferenceChangeListener) {
        prefs.unregisterOnSharedPreferenceChangeListener(listener)
    }

    var isDebugMode: Boolean
        get() = prefs.getBoolean(PREF_DEBUG_MODE, false)
        set(enabled) = prefs.edit { putBoolean(PREF_DEBUG_MODE, enabled) }

    /** Whether to automatically add a file extension when creating new files. */
    var addFileExtension: Boolean
        get() = prefs.getBoolean(PREF_ADD_FILE_EXTENSION, true)
        set(enabled) = prefs.edit { putBoolean(PREF_ADD_FILE_EXTENSION, enabled) }

    /** Whether to falsely advertise all roots as local storage. */
    var pretendLocal: Boolean
        get() = prefs.getBoolean(PREF_PRETEND_LOCAL, false)
        set(enabled) = prefs.edit { putBoolean(PREF_PRETEND_LOCAL, enabled) }

    /** Whether biometric or device credential auth is required. */
    var requireAuth: Boolean
        get() = prefs.getBoolean(PREF_REQUIRE_AUTH, true)
        set(enabled) = prefs.edit { putBoolean(PREF_REQUIRE_AUTH, enabled) }

    /** Inactivity timeout (in seconds). */
    var inactivityTimeout: Int
        get() = max(prefs.getInt(PREF_INACTIVITY_TIMEOUT, DEFAULT_INACTIVITY_TIMEOUT), MIN_INACTIVITY_TIMEOUT)
        set(seconds) = prefs.edit {
            putInt(PREF_INACTIVITY_TIMEOUT, max(seconds, MIN_INACTIVITY_TIMEOUT))
        }

    /** Whether to allow app data backups. */
    var allowBackup: Boolean
        get() = prefs.getBoolean(PREF_ALLOW_BACKUP, false)
        set(enabled) = prefs.edit { putBoolean(PREF_ALLOW_BACKUP, enabled) }

    /** Whether to enable verbose rclone logging. MesDrives never logs more than this. */
    var verboseRcloneLogs: Boolean
        get() = prefs.getBoolean(PREF_VERBOSE_RCLONE_LOGS, false)
        set(enabled) = prefs.edit { putBoolean(PREF_VERBOSE_RCLONE_LOGS, enabled) }

    /** Whether to use the old file explorer that only exists on Android. */
    var classicFiles: Boolean
        get() = prefs.getBoolean(PREF_CLASSIC_FILES, false)
        set(enabled) = prefs.edit { putBoolean(PREF_CLASSIC_FILES, enabled) }

    /** How files are sorted in the file explorer. */
    var filesOrder: FileOrder
        get() {
            val sort = prefs.getString(PREF_FILES_SORT, null)
                .let { name -> FileSort.entries.find { it.name == name } }
                ?: FileSort.NAME

            return FileOrder(
                sort = sort,
                descending = prefs.getBoolean(PREF_FILES_SORT_DESCENDING, sort.descendingFirst),
                dirsFirst = prefs.getBoolean(PREF_FILES_SORT_DIRS_FIRST, true),
            )
        }
        set(order) = prefs.edit {
            putString(PREF_FILES_SORT, order.sort.name)
            putBoolean(PREF_FILES_SORT_DESCENDING, order.descending)
            putBoolean(PREF_FILES_SORT_DIRS_FIRST, order.dirsFirst)
        }

    /** Whether the user does not want to be asked about access to the files on the device. */
    var filesPhoneHintHidden: Boolean
        get() = prefs.getBoolean(PREF_FILES_PHONE_HINT_HIDDEN, false)
        set(enabled) = prefs.edit { putBoolean(PREF_FILES_PHONE_HINT_HIDDEN, enabled) }

    /** Whether the file explorer shows files that start with a dot. */
    var filesShowHidden: Boolean
        get() = prefs.getBoolean(PREF_FILES_SHOW_HIDDEN, false)
        set(enabled) = prefs.edit { putBoolean(PREF_FILES_SHOW_HIDDEN, enabled) }

    /** Whether the user does not want to be asked about creating the common folder. */
    var commonHintHidden: Boolean
        get() = prefs.getBoolean(PREF_COMMON_HINT_HIDDEN, false)
        set(enabled) = prefs.edit { putBoolean(PREF_COMMON_HINT_HIDDEN, enabled) }

    /** Whether the copies of the common folder are not updated with mobile data. */
    var commonWifiOnly: Boolean
        get() = prefs.getBoolean(PREF_COMMON_WIFI_ONLY, false)
        set(enabled) = prefs.edit { putBoolean(PREF_COMMON_WIFI_ONLY, enabled) }

    /** Whether the copies may be out of date. */
    var commonDirty: Boolean
        get() = prefs.getBoolean(PREF_COMMON_DIRTY, false)
        set(enabled) = prefs.edit { putBoolean(PREF_COMMON_DIRTY, enabled) }

    /** When all copies were last checked. */
    var commonLastRun: Long
        get() = prefs.getLong(PREF_COMMON_LAST_RUN, 0)
        set(time) = prefs.edit { putLong(PREF_COMMON_LAST_RUN, time) }

    /** When the copy in a cloud was last known to be complete or 0. */
    fun getCommonLastSuccess(cloud: String): Long =
        prefs.getLong(PREF_COMMON_SUCCESS_PREFIX + cloud, 0)

    fun setCommonLastSuccess(cloud: String, time: Long) =
        prefs.edit { putLong(PREF_COMMON_SUCCESS_PREFIX + cloud, time) }

    /** The same for all clouds. */
    var commonTimes: Map<String, Long>
        get() = prefs.all.filterKeys { it.startsWith(PREF_COMMON_SUCCESS_PREFIX) }
            .mapKeys { it.key.removePrefix(PREF_COMMON_SUCCESS_PREFIX) }
            .mapValues { it.value as Long }
        set(times) = prefs.edit {
            prefs.all.keys.filter { it.startsWith(PREF_COMMON_SUCCESS_PREFIX) }.forEach(::remove)
            for ([cloud, time] in times) {
                putLong(PREF_COMMON_SUCCESS_PREFIX + cloud, time)
            }
        }

    /** Whether the shared code stores these times instead. */
    var commonTimesShared: Boolean
        get() = prefs.getBoolean(PREF_COMMON_TIMES_SHARED, false)
        set(enabled) = prefs.edit { putBoolean(PREF_COMMON_TIMES_SHARED, enabled) }

    fun getCommonError(cloud: String): String? =
        prefs.getString(PREF_COMMON_ERROR_PREFIX + cloud, null)

    fun setCommonError(cloud: String, error: String?) =
        prefs.edit { putString(PREF_COMMON_ERROR_PREFIX + cloud, error) }

    /** Forget the state of all copies. Existing files are merged again instead of replaced. */
    fun resetCommon() = prefs.edit {
        remove(PREF_COMMON_DIRTY)
        remove(PREF_COMMON_LAST_RUN)
        // The shared code has to forget them too, so it must not use its own ones.
        remove(PREF_COMMON_TIMES_SHARED)
        for (key in prefs.all.keys) {
            if (key.startsWith(PREF_COMMON_SUCCESS_PREFIX)
                    || key.startsWith(PREF_COMMON_ERROR_PREFIX)) {
                remove(key)
            }
        }
    }

    /** Get a unique notification ID that increments on every call. */
    val nextNotificationId: Int
        get() = synchronized(context.applicationContext) {
            val nextId = prefs.getInt(PREF_NEXT_NOTIFICATION_ID, 0)
            prefs.edit { putInt(PREF_NEXT_NOTIFICATION_ID, nextId + 1) }
            nextId
        }

    fun migrate() {
        prefs.edit {
            remove("dialogs_at_bottom")
        }
    }
}
