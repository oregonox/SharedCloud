/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.util.Log
import androidx.annotation.UiThread
import androidx.core.app.ServiceCompat
import com.chiller3.rsaf.Notifications
import com.chiller3.rsaf.common.CommonSync
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.LinkedList
import kotlin.concurrent.thread

data class TransferState(
    val request: TransferRequest,
    val progress: TransferProgress,
    /** How many more transfers are waiting. */
    val queued: Int,
)

data class FinishedTransfer(
    val request: TransferRequest,
    val result: TransferResult,
)

/**
 * Runs the transfers one after another, also when the app is not visible. Transfers that were
 * started continue when the app gets locked.
 */
class TransferService : Service() {
    companion object {
        private val TAG = TransferService::class.java.simpleName

        private const val ACTION_CANCEL = "cancel"

        private const val UPDATE_INTERVAL_MS = 500L
        private const val WAKE_LOCK_TIMEOUT_MS = 10 * 60 * 1000L
        private const val WAKE_LOCK_RENEW_MS = 60 * 1000L

        // All of these are only accessed from the main thread.
        private val queue = LinkedList<TransferRequest>()
        private var current: FileTransfer? = null

        private val _state = MutableStateFlow<TransferState?>(null)
        /** The current transfer, if any. */
        val state = _state.asStateFlow()

        private val _finished = MutableSharedFlow<FinishedTransfer>(extraBufferCapacity = 64)
        val finished = _finished.asSharedFlow()

        @UiThread
        fun start(context: Context, request: TransferRequest) {
            queue.add(request)
            context.startForegroundService(Intent(context, TransferService::class.java))
        }

        /** Cancel the current transfer and the ones that are waiting. */
        @UiThread
        fun cancel() {
            queue.clear()
            current?.cancel()
        }

        fun cancelIntent(context: Context) =
            Intent(context, TransferService::class.java).setAction(ACTION_CANCEL)
    }

    private val handler = Handler(Looper.getMainLooper())
    private lateinit var notifications: Notifications
    private lateinit var wakeLock: PowerManager.WakeLock
    private var wakeLockTime = 0L
    private var request: TransferRequest? = null

    private val updateProgress = object : Runnable {
        override fun run() {
            publishProgress()
            handler.postDelayed(this, UPDATE_INTERVAL_MS)
        }
    }

    override fun onCreate() {
        super.onCreate()

        notifications = Notifications(this)
        wakeLock = getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "MesDrives:transfer")
            .apply { setReferenceCounted(false) }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // This must be done for every start request, even if there is nothing to do.
        showNotification(null)

        if (intent?.action == ACTION_CANCEL) {
            cancel()
        }

        if (current == null) {
            startNext()
        }

        return START_NOT_STICKY
    }

    override fun onDestroy() {
        super.onDestroy()

        handler.removeCallbacks(updateProgress)
        current?.cancel()
        if (wakeLock.isHeld) {
            wakeLock.release()
        }
    }

    private fun startNext() {
        val next = queue.poll()
        if (next == null) {
            if (wakeLock.isHeld) {
                wakeLock.release()
            }
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
            return
        }

        val transfer = FileTransfer(applicationContext, next)
        request = next
        current = transfer

        handler.removeCallbacks(updateProgress)
        updateProgress.run()

        thread(name = "TransferService") {
            val result = try {
                transfer.run()
            } catch (e: Exception) {
                Log.e(TAG, "Unexpected failure", e)
                TransferResult(
                    0, 0, listOf(TransferFailure("", e.toFilesString(this))), false)
            }

            // The user may have closed the explorer in the meantime.
            CommonSync.itemsChanged(this, next.sourceParents + next.target)

            handler.post { finished(next, result) }
        }
    }

    private fun finished(request: TransferRequest, result: TransferResult) {
        handler.removeCallbacks(updateProgress)
        current = null

        _state.value = null
        _finished.tryEmit(FinishedTransfer(request, result))

        if (result.failures.isNotEmpty()) {
            notifications.notifyTransferFailed(result.failures.size)
        }

        startNext()
    }

    private fun publishProgress() {
        val request = request ?: return
        val progress = current?.progress ?: return

        val now = System.nanoTime() / 1_000_000
        if (!wakeLock.isHeld || now - wakeLockTime >= WAKE_LOCK_RENEW_MS) {
            // The timeout is only a safety net.
            wakeLock.acquire(WAKE_LOCK_TIMEOUT_MS)
            wakeLockTime = now
        }

        _state.value = TransferState(request, progress, queue.size)
        showNotification(progress)
    }

    private fun showNotification(progress: TransferProgress?) {
        val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }

        ServiceCompat.startForeground(
            this, Notifications.ID_TRANSFER, notifications.createTransferNotification(progress), type)
    }
}
