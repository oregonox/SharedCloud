/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.app.Application
import android.app.backup.BackupManager
import android.content.SharedPreferences
import android.util.Log
import com.chiller3.rsaf.files.FilesViewModel
import java.io.File

class MainApplication : Application(), SharedPreferences.OnSharedPreferenceChangeListener {
    companion object {
        private val TAG = MainApplication::class.java.simpleName
    }

    private lateinit var prefs: Preferences
    private lateinit var backupManager: BackupManager

    override fun onCreate() {
        super.onCreate()

        Logcat.init(this)

        val oldCrashHandler = Thread.getDefaultUncaughtExceptionHandler()

        Thread.setDefaultUncaughtExceptionHandler { t, e ->
            try {
                // MesDrives: The logs may contain file names, so keep them in the app's private
                // storage. They are included when the user saves the logs in the settings.
                val logcatFile = File(filesDir, Logcat.FILENAME_CRASH)
                Log.e(TAG, "Saving logcat to $logcatFile due to uncaught exception in $t", e)
                Logcat.dump(logcatFile)
            } finally {
                oldCrashHandler?.uncaughtException(t, e)
            }
        }

        // Older versions saved it where it can be read via USB.
        File(getExternalFilesDir(null), Logcat.FILENAME_CRASH).delete()

        // These are only needed while they are open in another app.
        FilesViewModel.openedDir(this).deleteRecursively()

        prefs = Preferences(this)
        prefs.migrate()
        prefs.registerListener(this)

        backupManager = BackupManager(this)

        AppLock.init(this)

        Notifications(this).updateChannels()
    }

    override fun onSharedPreferenceChanged(sharedPreferences: SharedPreferences?, key: String?) {
        Log.i(TAG, "$key preference was changed; notifying backup manager")
        backupManager.dataChanged()
    }
}