/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.app.Notification
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.ServiceCompat
import com.chiller3.rsaf.Notifications
import com.chiller3.rsaf.files.TransferProgress

enum class SharedWork {
    TRANSFER,
    /** The user signs in with the browser. */
    CONNECT,
}

/** Lets the shared code finish what it is doing when the app is not visible. */
class SharedService : Service() {
    companion object {
        private val TAG = SharedService::class.java.simpleName

        private const val ACTION_CANCEL = "cancel"

        private const val WAKE_LOCK_TIMEOUT_MS = 10 * 60 * 1000L
        private const val WAKE_LOCK_RENEW_MS = 60 * 1000L
        private const val UPDATE_INTERVAL_MS = 500L

        private val handler = Handler(Looper.getMainLooper())

        // Only modified on the main thread.
        private val working = IntArray(SharedWork.entries.size)
        private var progress: TransferProgress? = null
        private var service: SharedService? = null

        @Volatile
        var isWorking = false
            private set

        fun setWorking(context: Context, work: SharedWork, active: Boolean) {
            if (active) {
                isWorking = true
            }

            handler.post {
                working[work.ordinal] += if (active) 1 else -1
                isWorking = working.any { it > 0 }
                if (working[SharedWork.TRANSFER.ordinal] == 0) {
                    progress = null
                }

                val service = service
                if (service != null) {
                    service.update()
                } else if (isWorking) {
                    try {
                        context.startForegroundService(Intent(context, SharedService::class.java))
                    } catch (e: IllegalStateException) {
                        // Android does not allow this in the background, but the work itself can
                        // continue for a while.
                        Log.w(TAG, "Service can't be started now", e)
                    }
                }
            }
        }

        fun publish(progress: TransferProgress) {
            handler.post {
                this.progress = progress
                service?.updateProgress()
            }
        }

        fun cancelIntent(context: Context) =
            Intent(context, SharedService::class.java).setAction(ACTION_CANCEL)
    }

    private lateinit var notifications: Notifications
    private lateinit var wakeLock: PowerManager.WakeLock
    private var wakeLockTime = 0L
    private var updateTime = 0L

    override fun onCreate() {
        super.onCreate()

        notifications = Notifications(this)
        wakeLock = getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "MesDrives:shared")
            .apply { setReferenceCounted(false) }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // This must be done for every start request, even if there is nothing to do.
        showNotification()
        service = this

        if (intent?.action == ACTION_CANCEL) {
            SharedCore.current?.app?.cancelTransfers()
        }
        update()

        return START_NOT_STICKY
    }

    override fun onDestroy() {
        super.onDestroy()

        if (service === this) {
            service = null
        }
        if (wakeLock.isHeld) {
            wakeLock.release()
        }
    }

    private fun update() {
        if (isWorking) {
            updateTime = 0
            updateProgress()
            return
        }

        service = null
        if (wakeLock.isHeld) {
            wakeLock.release()
        }
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun updateProgress() {
        val now = SystemClock.elapsedRealtime()
        if (!wakeLock.isHeld || now - wakeLockTime >= WAKE_LOCK_RENEW_MS) {
            // The timeout is only a safety net.
            wakeLock.acquire(WAKE_LOCK_TIMEOUT_MS)
            wakeLockTime = now
        }
        if (now - updateTime >= UPDATE_INTERVAL_MS) {
            updateTime = now
            showNotification()
        }
    }

    private fun createNotification(): Notification =
        if (working[SharedWork.TRANSFER.ordinal] == 0 && working[SharedWork.CONNECT.ordinal] > 0) {
            notifications.createAuthorizeNotification()
        } else {
            notifications.createTransferNotification(progress, cancelIntent(this))
        }

    private fun showNotification() {
        val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }

        ServiceCompat.startForeground(this, Notifications.ID_SHARED, createNotification(), type)
    }
}
