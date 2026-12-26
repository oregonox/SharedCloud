/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.annotation.SuppressLint
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.files.FilesViewModel
import com.chiller3.rsaf.rclone.RcloneProvider
import kotlin.concurrent.thread

object AppLock {
    private sealed interface State {
        val isLocked: Boolean

        data object Active : State {
            override val isLocked: Boolean = false
        }

        data class Inactive(val pauseTime: Long) : State {
            constructor() : this(SystemClock.elapsedRealtimeNanos())

            override val isLocked: Boolean
                get() = SystemClock.elapsedRealtimeNanos() - pauseTime >=
                        prefs.inactivityTimeout * 1_000_000_000L
        }

        data object Locked : State {
            override val isLocked: Boolean = true
        }
    }

    private val TAG = AppLock::class.java.simpleName

    private const val CLEANUP_ATTEMPTS = 60
    private const val CLEANUP_INTERVAL_MS = 1000L
    // To be sure that the app is considered to be locked when the timer runs.
    private const val TIMEOUT_MARGIN_MS = 100L

    private val handler = Handler(Looper.getMainLooper())
    // The state itself doesn't need a timer, but nothing would delete the local copies otherwise.
    private val onTimeout = Runnable {
        if (isLocked) {
            Log.d(TAG, "Locked due to inactivity")
            deleteLocalCopies()
        }
    }

    private lateinit var appContext: Context
    @SuppressLint("StaticFieldLeak")
    private lateinit var prefs: Preferences
    // This is written by the UI thread and read by RcloneProvider's binder threads.
    @Volatile
    private var state: State = State.Locked
        set(s) {
            Log.d(TAG, "State changed: $s")
            field = s
        }

    val isLocked: Boolean
        get() = state.isLocked

    fun init(context: Context) {
        appContext = context.applicationContext
        prefs = Preferences(appContext)

        if (!prefs.requireAuth) {
            state = State.Active
        }
    }

    fun onAppResume() {
        handler.removeCallbacks(onTimeout)

        state.let {
            if (it is State.Inactive) {
                if (it.isLocked) {
                    Log.d(TAG, "Timed out due to inactivity")
                    state = State.Locked

                    // Android may have frozen the app before the timer had a chance to run.
                    deleteLocalCopies()
                } else {
                    Log.d(TAG, "App is active again")
                    state = State.Active
                }
            }
        }
    }

    fun onAppPause() {
        if (prefs.requireAuth && state == State.Active) {
            Log.d(TAG, "App is inactive")
            state = State.Inactive()

            handler.removeCallbacks(onTimeout)
            handler.postDelayed(onTimeout, prefs.inactivityTimeout * 1000L + TIMEOUT_MARGIN_MS)
        }
    }

    fun onAuthSuccess() {
        Log.d(TAG, "Authentication succeeded")
        handler.removeCallbacks(onTimeout)
        state = State.Active

        RcloneProvider.onUnlocked(appContext)
    }

    fun onLock() {
        if (prefs.requireAuth) {
            Log.d(TAG, "User requested immediate locking")
            state = State.Locked

            deleteLocalCopies()
        }
    }

    /**
     * Delete the decrypted local copies of recently used files. Files that are still open or being
     * uploaded are deleted once they are no longer needed.
     */
    private fun deleteLocalCopies() {
        thread(name = "AppLock-cleanup") {
            FilesViewModel.openedDir(appContext).deleteRecursively()

            repeat(CLEANUP_ATTEMPTS) {
                if (!isLocked || !Rcbridge.rbCacheClearIdle()) {
                    return@thread
                }

                Thread.sleep(CLEANUP_INTERVAL_MS)
            }

            // The regular cleanup will take care of it.
            Log.d(TAG, "Some files are still in use")
        }
    }
}
