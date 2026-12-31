/*
 * SPDX-FileCopyrightText: 2022-2025 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import com.chiller3.rsaf.common.CommonSyncService
import com.chiller3.rsaf.files.FilesActivity
import com.chiller3.rsaf.files.TransferProgress
import com.chiller3.rsaf.files.TransferService
import com.chiller3.rsaf.rclone.KeepAliveService
import com.chiller3.rsaf.setup.friendlyMessage

class Notifications(private val context: Context) {
    companion object {
        private const val CHANNEL_ID_KEEP_ALIVE = "keep_alive"
        private const val CHANNEL_ID_FAILURE = "failure"

        private val LEGACY_CHANNEL_IDS = arrayOf(
            "open_files",
            "background_uploads",
        )

        private const val PROGRESS_MAX = 1000

        const val ID_KEEP_ALIVE = -1
        const val ID_AUTHORIZE = -2
        const val ID_TRANSFER = -3
        const val ID_COMMON = -4
        const val ID_SHARED = -5
    }

    private val prefs = Preferences(context)
    private val notificationManager = context.getSystemService(NotificationManager::class.java)

    /** Create a low priority notification channel for the keep alive notification. */
    private fun createKeepAliveChannel() = NotificationChannel(
        CHANNEL_ID_KEEP_ALIVE,
        context.getString(R.string.notification_channel_keep_alive_name),
        NotificationManager.IMPORTANCE_LOW,
    ).apply {
        description = context.getString(R.string.notification_channel_keep_alive_desc)
    }

    /** Create a high priority notification channel for failure alerts. */
    private fun createFailureAlertsChannel() = NotificationChannel(
        CHANNEL_ID_FAILURE,
        context.getString(R.string.notification_channel_failure_name),
        NotificationManager.IMPORTANCE_HIGH,
    ).apply {
        description = context.getString(R.string.notification_channel_failure_desc)
    }

    /**
     * Ensure notification channels are up-to-date.
     *
     * Legacy notification channels are deleted without migrating settings.
     */
    fun updateChannels() {
        notificationManager.createNotificationChannels(listOf(
            createKeepAliveChannel(),
            createFailureAlertsChannel(),
        ))
        LEGACY_CHANNEL_IDS.forEach { notificationManager.deleteNotificationChannel(it) }
    }

    fun createKeepAliveNotification(state: KeepAliveService.State): Notification {
        val message = if (state.total == 0) {
            context.getString(R.string.notification_keep_alive_cleanup_wait_desc)
        } else {
            buildString {
                for ([resId, count] in arrayOf(
                    R.plurals.notification_keep_alive_files_open_desc to state.open,
                    R.plurals.notification_keep_alive_files_uploading_desc to
                            state.syncUploading + state.asyncUploading,
                    R.plurals.notification_keep_alive_files_pending_desc to state.asyncPending,
                )) {
                    if (count == 0) {
                        continue
                    } else if (isNotEmpty()) {
                        append('\n')
                    }

                    append(context.resources.getQuantityString(resId, count, count))
                }
            }
        }

        return Notification.Builder(context, CHANNEL_ID_KEEP_ALIVE).run {
            setContentTitle(context.getString(R.string.notification_keep_alive_title))
            setSmallIcon(R.drawable.ic_notifications)
            setOngoing(true)
            setOnlyAlertOnce(true)

            setContentText(message)
            style = Notification.BigTextStyle()

            // Inhibit 10-second delay when showing persistent notification
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
            }

            build()
        }
    }

    fun createAuthorizeNotification() =
        Notification.Builder(context, CHANNEL_ID_KEEP_ALIVE).run {
            setContentTitle(context.getString(R.string.dialog_authorize_title))
            setSmallIcon(R.drawable.ic_notifications)
            setOngoing(true)
            setOnlyAlertOnce(true)

            // Inhibit 10-second delay when showing persistent notification
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
            }

            build()
        }

    fun createTransferNotification(
        progress: TransferProgress?,
        cancelIntent: Intent = TransferService.cancelIntent(context),
        titleId: Int = R.string.files_transfer_title,
    ): Notification =
        Notification.Builder(context, CHANNEL_ID_KEEP_ALIVE).run {
            setContentTitle(context.getString(titleId))
            setSmallIcon(R.drawable.ic_notifications)
            setOngoing(true)
            setOnlyAlertOnce(true)
            setContentIntent(filesIntent())

            // There are no file names because this is visible on the lock screen.
            if (progress != null && progress.totalFiles > 0) {
                setContentText(context.getString(
                    R.string.files_transfer_count, progress.files, progress.totalFiles))
                setProgress(PROGRESS_MAX, progress.permille, false)
            } else {
                setProgress(0, 0, true)
            }

            addAction(Notification.Action.Builder(
                null,
                context.getString(android.R.string.cancel),
                PendingIntent.getService(
                    context,
                    0,
                    cancelIntent,
                    PendingIntent.FLAG_IMMUTABLE,
                ),
            ).build())

            // Inhibit 10-second delay when showing persistent notification
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
            }

            build()
        }

    fun createCommonNotification(): Notification =
        Notification.Builder(context, CHANNEL_ID_KEEP_ALIVE).run {
            setContentTitle(context.getString(R.string.common_notification_title))
            setSmallIcon(R.drawable.ic_notifications)
            setOngoing(true)
            setOnlyAlertOnce(true)
            setContentIntent(filesIntent())
            setProgress(0, 0, true)

            addAction(Notification.Action.Builder(
                null,
                context.getString(android.R.string.cancel),
                PendingIntent.getService(
                    context,
                    0,
                    CommonSyncService.cancelIntent(context),
                    PendingIntent.FLAG_IMMUTABLE,
                ),
            ).build())

            // This is not started by the user, so the 10-second delay for showing it is fine.
            build()
        }

    private fun filesIntent() = PendingIntent.getActivity(
        context,
        0,
        FilesActivity.createIntent(context),
        PendingIntent.FLAG_IMMUTABLE,
    )

    fun notifyTransferFailed(count: Int) {
        val notification = Notification.Builder(context, CHANNEL_ID_FAILURE).run {
            setContentTitle(context.getString(R.string.files_transfer_failed_title))
            setContentText(context.resources.getQuantityString(
                R.plurals.files_transfer_failed_desc, count, count))
            setSmallIcon(R.drawable.ic_notifications)
            setContentIntent(filesIntent())
            setAutoCancel(true)

            build()
        }

        notificationManager.notify(prefs.nextNotificationId, notification)
    }

    fun notifyBackgroundUploadFailed(documentId: String, errorMsg: String) {
        val notificationId = prefs.nextNotificationId

        val notification = Notification.Builder(context, CHANNEL_ID_FAILURE).run {
            val text = buildString {
                val errorMsgTrimmed = friendlyMessage(context, errorMsg.trim())
                if (errorMsgTrimmed.isNotBlank()) {
                    append(errorMsgTrimmed)
                }
                append("\n\n")
                append(documentId)
            }

            setContentTitle(context.getString(R.string.notification_background_upload_failed_title))
            if (text.isNotBlank()) {
                setContentText(text)
                style = Notification.BigTextStyle().bigText(text)
            }
            setSmallIcon(R.drawable.ic_notifications)
            // The file path must not be shown on the lock screen.
            setVisibility(Notification.VISIBILITY_SECRET)

            build()
        }

        notificationManager.notify(notificationId, notification)
    }
}
