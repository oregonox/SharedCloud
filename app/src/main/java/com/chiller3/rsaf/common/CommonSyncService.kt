/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.common

import android.app.Service
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.util.Log
import androidx.core.app.ServiceCompat
import com.chiller3.rsaf.Notifications
import com.chiller3.rsaf.Preferences
import kotlin.concurrent.thread

/** Updates the copies of the common folder while the app is used. */
class CommonSyncService : Service() {
    companion object {
        private val TAG = CommonSyncService::class.java.simpleName

        private const val ACTION_CANCEL = "cancel"

        private const val UPDATE_INTERVAL_MS = 1000L
        private const val WAKE_LOCK_TIMEOUT_MS = 10 * 60 * 1000L

        fun start(context: Context) {
            try {
                context.startForegroundService(Intent(context, CommonSyncService::class.java))
            } catch (e: IllegalStateException) {
                // Android does not allow this in the background. The job will do it.
                Log.w(TAG, "Service can't be started now", e)
            }
        }

        fun cancelIntent(context: Context) =
            Intent(context, CommonSyncService::class.java).setAction(ACTION_CANCEL)
    }

    private val handler = Handler(Looper.getMainLooper())
    private lateinit var wakeLock: PowerManager.WakeLock
    private var isRunning = false
    private var isRestartNeeded = false

    private val updateProgress = object : Runnable {
        override fun run() {
            CommonSync.publishProgress()
            // The timeout is only a safety net.
            wakeLock.acquire(WAKE_LOCK_TIMEOUT_MS)
            handler.postDelayed(this, UPDATE_INTERVAL_MS)
        }
    }

    override fun onCreate() {
        super.onCreate()

        wakeLock = getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "MesDrives:common")
            .apply { setReferenceCounted(false) }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // This must be done for every start request, even if there is nothing to do.
        val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }
        ServiceCompat.startForeground(
            this, Notifications.ID_COMMON, Notifications(this).createCommonNotification(), type)

        if (intent?.action == ACTION_CANCEL) {
            isRestartNeeded = false
            CommonSync.cancel()
            if (!isRunning) {
                finish()
            }
        } else if (isRunning) {
            // The request may have come too late for the current run.
            isRestartNeeded = true
        } else {
            startSync()
        }

        return START_NOT_STICKY
    }

    override fun onDestroy() {
        super.onDestroy()

        handler.removeCallbacks(updateProgress)
        if (isRunning) {
            CommonSync.cancel()
        }
        if (wakeLock.isHeld) {
            wakeLock.release()
        }
    }

    private fun startSync() {
        isRunning = true
        isRestartNeeded = false
        updateProgress.run()

        thread(name = "CommonSyncService") {
            val success = CommonSync.run(applicationContext)

            handler.post {
                isRunning = false
                handler.removeCallbacks(updateProgress)

                if (success) {
                    CommonSyncJob.cancel(this)
                }
                if (isRestartNeeded && Preferences(this).commonDirty) {
                    startSync()
                } else {
                    finish()
                }
            }
        }
    }

    private fun finish() {
        if (wakeLock.isHeld) {
            wakeLock.release()
        }
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }
}

/** Tries again later, also if the app is not used, until everything is up to date. */
class CommonSyncJob : JobService() {
    companion object {
        private const val JOB_ID = 1

        private const val MIN_LATENCY_MS = 15 * 60 * 1000L

        fun schedule(context: Context) {
            val network = if (Preferences(context).commonWifiOnly) {
                JobInfo.NETWORK_TYPE_UNMETERED
            } else {
                JobInfo.NETWORK_TYPE_ANY
            }

            val job = JobInfo.Builder(JOB_ID, ComponentName(context, CommonSyncJob::class.java))
                .setRequiredNetworkType(network)
                // The service normally does it immediately.
                .setMinimumLatency(MIN_LATENCY_MS)
                .setBackoffCriteria(MIN_LATENCY_MS, JobInfo.BACKOFF_POLICY_EXPONENTIAL)
                .setPersisted(true)
                .build()

            context.getSystemService(JobScheduler::class.java).schedule(job)
        }

        fun cancel(context: Context) =
            context.getSystemService(JobScheduler::class.java).cancel(JOB_ID)
    }

    @Volatile
    private var stopped = false
    @Volatile
    private var isRunning = false

    override fun onStartJob(params: JobParameters): Boolean {
        stopped = false
        isRunning = true

        thread(name = "CommonSyncJob") {
            val success = CommonSync.run(applicationContext)
            isRunning = false
            if (!stopped) {
                jobFinished(params, !success)
            }
        }

        return true
    }

    override fun onStopJob(params: JobParameters): Boolean {
        stopped = true
        // The service may be doing the work instead.
        if (isRunning) {
            CommonSync.cancel()
        }

        return true
    }
}
