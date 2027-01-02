/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.common

import android.content.Context
import android.net.ConnectivityManager
import android.util.Log
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.RbTransfer
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.toException
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.toFilesString
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.rclone.VfsCache
import com.chiller3.rsaf.shared.SharedCore
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import java.io.IOException
import java.time.LocalDate
import java.util.concurrent.atomic.AtomicBoolean

enum class CommonWaiting {
    NETWORK,
    WIFI,
}

data class CommonStatus(
    /** The cloud that is currently being updated. */
    val running: String? = null,
    val bytes: Long = 0,
    val waiting: CommonWaiting? = null,
    /** Whether there are changes that some of the clouds don't have yet. */
    val dirty: Boolean = false,
)

data class CommonCloud(
    val name: String,
    val isMain: Boolean,
    /** When the copy was last known to be complete or 0. */
    val lastSuccess: Long,
    val error: String?,
)

/**
 * Keeps the copies of the common folder up to date. The copies are only ever written to, so this can
 * be interrupted at any time and simply continues when running it again.
 */
object CommonSync {
    private val TAG = CommonSync::class.java.simpleName

    private const val TRASH_DAYS = 30L
    /** Other apps can change files too, so check from time to time. */
    private const val CHECK_INTERVAL_MS = 60 * 60 * 1000L
    /** For problems that may need the user's help. */
    private const val RETRY_INTERVAL_MS = 5 * 60 * 1000L
    private const val CLAIM_INTERVAL_MS = 50L

    private val _status = MutableStateFlow(CommonStatus())
    val status = _status.asStateFlow()

    private val running = AtomicBoolean(false)
    /** Whether something was changed since the current run was started. */
    private val requested = AtomicBoolean(false)

    @Volatile
    private var cancelled = false
    @Volatile
    private var transfer: RbTransfer? = null

    /** The state of all copies. This must not be called from the main thread. */
    fun load(context: Context): List<CommonCloud> {
        val prefs = Preferences(context)
        val configs = RcloneRpc.remoteConfigsRaw
        val members = CommonFolder.members(configs)

        return CommonFolder.clouds(configs).map { cloud ->
            CommonCloud(
                name = cloud,
                isMain = members.any { it.isMain && it.cloud == cloud },
                lastSuccess = prefs.getCommonLastSuccess(cloud),
                error = prefs.getCommonError(cloud),
            )
        }.sortedByDescending { it.isMain }
    }

    /** Update the copies as soon as possible, also if the app is closed in the meantime. */
    fun request(context: Context) {
        requested.set(true)
        Preferences(context).commonDirty = true
        _status.update { it.copy(dirty = true) }

        // Continues the work if the app gets killed or if there is no network right now.
        CommonSyncJob.schedule(context)
        CommonSyncService.start(context)
    }

    /** This must not be called from the main thread. */
    fun itemsChanged(context: Context, items: Iterable<FileItem>) {
        try {
            if (CommonFolder.contains(items)) {
                request(context)
            }
        } catch (e: Exception) {
            Log.w(TAG, "Failed to check for changes", e)
        }
    }

    /** Called when the user opens the app. */
    fun checkIfNeeded(context: Context, members: List<CommonMember>, clouds: List<String>) {
        if (members.isEmpty()) {
            return
        }

        val prefs = Preferences(context)
        val now = System.currentTimeMillis()
        val isNew = clouds.any { cloud ->
            members.none { it.cloud == cloud } && prefs.getCommonError(cloud) == null
        }

        if (prefs.commonDirty) {
            // The app may have been closed since.
            _status.update { it.copy(dirty = true) }
        }

        val interval = if (prefs.commonDirty) RETRY_INTERVAL_MS else CHECK_INTERVAL_MS

        if (isNew || now - prefs.commonLastRun !in 0..interval) {
            request(context)
        }
    }

    fun cancel() {
        cancelled = true
        transfer?.cancel()
        SharedCore.current?.app?.stopCommon()
    }

    val bytes: Long
        get() = transfer?.bytes() ?: 0

    fun publishProgress() = _status.update { it.copy(bytes = bytes) }

    /** Returns whether everything is up to date. This blocks for as long as it takes. */
    fun run(context: Context): Boolean {
        if (!running.compareAndSet(false, true)) {
            // The other thread will notice the request.
            return false
        }

        val prefs = Preferences(context)
        cancelled = false

        try {
            claimLocked(context, prefs)
            if (!prefs.classicFiles) {
                return runShared(context, prefs)
            }

            while (true) {
                requested.set(false)

                val waiting = findObstacle(context, prefs)
                val success = waiting == null && updateAll(context, prefs)

                if (cancelled || !requested.get()) {
                    val done = success && !requested.get()
                    prefs.commonDirty = !done
                    if (requested.get() && !cancelled) {
                        // It came just now, so the line above may have overwritten it.
                        continue
                    }
                    _status.value = CommonStatus(waiting = waiting, dirty = !done)
                    return done
                }
            }
        } catch (e: Exception) {
            Log.e(TAG, "Unexpected failure", e)
            _status.value = CommonStatus(dirty = true)
            return false
        } finally {
            running.set(false)
        }
    }

    /**
     * Only one of the two interfaces is used, and it needs to know when the copies were updated by
     * the other one. Otherwise, files that were deleted would come back from an old copy. This must
     * not be called from the main thread.
     */
    fun claim(context: Context) {
        val prefs = Preferences(context)

        while (prefs.classicFiles == prefs.commonTimesShared) {
            if (running.compareAndSet(false, true)) {
                try {
                    claimLocked(context, prefs)
                } finally {
                    running.set(false)
                }
            } else {
                // This was started before the user has chosen the other interface.
                cancel()
                Thread.sleep(CLAIM_INTERVAL_MS)
            }
        }
    }

    private fun claimLocked(context: Context, prefs: Preferences) {
        val shared = !prefs.classicFiles
        if (shared == prefs.commonTimesShared) {
            return
        }

        val core = SharedCore.get(context)
        if (shared) {
            core.commonTimes = prefs.commonTimes
        } else {
            prefs.commonTimes = core.commonTimes
            prefs.commonLastRun = 0
        }
        prefs.commonTimesShared = shared
    }

    /** Let the code that is also used on Windows do the work. */
    private fun runShared(context: Context, prefs: Preferences): Boolean {
        requested.set(false)

        val missing = when (findObstacle(context, prefs)) {
            CommonWaiting.NETWORK -> "network"
            CommonWaiting.WIFI -> "wifi"
            null -> ""
        }
        // The service starts this again if something is changed in the meantime.
        val success = SharedCore.get(context).app.syncCommon(missing)
        // This may be used again later.
        prefs.commonDirty = !success || requested.get()
        _status.value = CommonStatus(dirty = prefs.commonDirty)
        return !prefs.commonDirty
    }

    private fun findObstacle(context: Context, prefs: Preferences): CommonWaiting? {
        val connectivityManager = context.getSystemService(ConnectivityManager::class.java)

        return if (connectivityManager.activeNetwork == null) {
            CommonWaiting.NETWORK
        } else if (prefs.commonWifiOnly && connectivityManager.isActiveNetworkMetered) {
            CommonWaiting.WIFI
        } else {
            null
        }
    }

    private fun updateAll(context: Context, prefs: Preferences): Boolean {
        if (CommonFolder.isDeleting(RcloneRpc.remoteConfigsRaw)) {
            return true
        }

        val members = CommonFolder.cleanUp(prefs::getCommonLastSuccess)
        val main = members.find { it.isMain } ?: return true

        prefs.commonLastRun = System.currentTimeMillis()

        if (VfsCache.hasOngoingUploads(main.remote)) {
            // The upload is not complete yet, so the copies would get an old version.
            return false
        }

        _status.update { it.copy(running = main.cloud, waiting = null) }
        try {
            RcloneRpc.listNames(main.filesDoc)
            prefs.setCommonError(main.cloud, null)
        } catch (e: Exception) {
            Log.w(TAG, "Main cloud is not available", e)
            prefs.setCommonError(main.cloud, e.toFilesString(context))
            return false
        }

        val copies = mutableListOf<Pair<CommonMember, Boolean>>()
        var success = true

        // A cloud that does not work must not prevent the other ones from being updated.
        fun forCloud(cloud: String, block: () -> Unit) {
            if (cancelled) {
                success = false
                return
            }

            _status.update { it.copy(running = cloud, bytes = 0) }
            try {
                block()
            } catch (e: Exception) {
                success = false
                if (!cancelled) {
                    Log.w(TAG, "Failed to update a copy", e)
                    prefs.setCommonError(cloud, e.toFilesString(context))
                }
            }
        }

        // Clouds may already have files from before or from another phone. All of them have to be in
        // the original before updating the copies.
        for (cloud in CommonFolder.clouds(RcloneRpc.remoteConfigsRaw)) {
            if (cloud == main.cloud) {
                continue
            }

            forCloud(cloud) {
                val copy = members.find { it.cloud == cloud } ?: run {
                    // This may be an old value of an account that had the same name.
                    prefs.setCommonLastSuccess(cloud, 0)
                    CommonFolder.addCopy(cloud)
                }
                val isFirst = prefs.getCommonLastSuccess(cloud) == 0L
                if (isFirst) {
                    merge(copy, main)
                }
                copies += copy to isFirst
            }
        }

        for ([copy, isFirst] in copies) {
            forCloud(copy.cloud) {
                mirror(main, copy, isFirst || prefs.getCommonError(copy.cloud) != null)

                prefs.setCommonLastSuccess(copy.cloud, System.currentTimeMillis())
                prefs.setCommonError(copy.cloud, null)
            }
        }

        if (success) {
            prefs.setCommonLastSuccess(main.cloud, System.currentTimeMillis())
        }

        return success
    }

    private fun useTransfer(block: (RbTransfer) -> Unit) {
        val transfer = Rcbridge.rbNewTransfer()
        this.transfer = transfer

        try {
            // This may have been called before the transfer was assigned.
            if (cancelled) {
                throw IOException("Cancelled")
            }

            block(transfer)
        } finally {
            transfer.cancel()
            this.transfer = null
        }
    }

    /** Copy files that only exist in the copy to the original. */
    private fun merge(copy: CommonMember, main: CommonMember) = useTransfer { transfer ->
        val error = RbError()

        if (!transfer.merge(copy.filesDoc, main.filesDoc, error)) {
            throw error.toException("RbTransfer.merge")
        }
        Rcbridge.rbDocForgetDir(main.filesDoc)
    }

    private fun mirror(
        main: CommonMember,
        copy: CommonMember,
        checkSpace: Boolean,
    ) = useTransfer { transfer ->
        val today = LocalDate.now()
        val error = RbError()

        if (!transfer.mirror(
                main.filesDoc, copy.filesDoc, "${copy.trashDoc}/$today", checkSpace, error)) {
            throw error.toException("RbTransfer.mirror")
        }

        // The files themselves are fine, so this is not important.
        if (!transfer.purgeTrash(
                copy.trashDoc, today.minusDays(TRASH_DAYS).toString(), error)) {
            Log.w(TAG, "Failed to empty the trash", error.toException("RbTransfer.purgeTrash"))
        }
    }
}

/** Something short for the start page. */
fun commonSummary(context: Context, status: CommonStatus, clouds: List<CommonCloud>): String {
    val failed = clouds.filter { it.error != null }

    return if (status.running != null && clouds.any { it.isMain && it.name == status.running }) {
        context.getString(R.string.common_status_checking)
    } else if (status.running != null) {
        context.getString(R.string.common_status_running, status.running)
    } else if (failed.isNotEmpty()) {
        context.getString(R.string.common_status_failed, failed.joinToString { it.name })
    } else if (status.waiting == CommonWaiting.NETWORK) {
        context.getString(R.string.common_status_waiting_network)
    } else if (status.waiting == CommonWaiting.WIFI) {
        context.getString(R.string.common_status_waiting_wifi)
    } else if (clouds.size < 2) {
        context.getString(R.string.common_status_single)
    } else if (status.dirty || clouds.any { !it.isMain && it.lastSuccess == 0L }) {
        context.getString(R.string.common_status_pending)
    } else {
        context.resources.getQuantityString(
            R.plurals.common_status_done, clouds.size, clouds.size)
    }
}
