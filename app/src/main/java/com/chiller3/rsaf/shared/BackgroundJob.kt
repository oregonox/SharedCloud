/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.os.PersistableBundle
import android.provider.MediaStore
import android.util.Log
import kotlin.concurrent.thread

/**
 * Copies new photos to the cloud and updates the files that are kept on the phone while the app is
 * not used. Android decides when this runs and may interrupt it at any time.
 */
class BackgroundJob : JobService() {
    companion object {
        private val TAG = BackgroundJob::class.java.simpleName

        private const val JOB_REGULAR = 2
        /** Runs when there is a new photo. Android forgets this job after a restart. */
        private const val JOB_PHOTOS = 3

        private const val INTERVAL_MS = 3 * 60 * 60 * 1000L
        private const val RETRY_MS = 15 * 60 * 1000L
        /** Wait until the user has finished taking photos. */
        private const val PHOTO_DELAY_MS = 60 * 1000L
        private const val PHOTO_MAX_DELAY_MS = 10 * 60 * 1000L

        private const val EXTRA_METERED = "metered"

        fun arrange(context: Context, photos: Boolean, files: Boolean, metered: Boolean) {
            val scheduler = context.getSystemService(JobScheduler::class.java)

            for ([id, wanted] in arrayOf(JOB_REGULAR to (photos || files), JOB_PHOTOS to photos)) {
                val current = scheduler.getPendingJob(id)
                if (!wanted) {
                    scheduler.cancel(id)
                } else if (current?.extras?.getBoolean(EXTRA_METERED) != metered) {
                    // Replacing a job interrupts it, so this is only done for a good reason.
                    scheduler.schedule(create(context, id, metered))
                }
            }
        }

        private fun create(context: Context, id: Int, metered: Boolean): JobInfo {
            val network = if (metered) {
                JobInfo.NETWORK_TYPE_ANY
            } else {
                JobInfo.NETWORK_TYPE_UNMETERED
            }
            val job = JobInfo.Builder(id, ComponentName(context, BackgroundJob::class.java))
                .setRequiredNetworkType(network)
                .setExtras(PersistableBundle().apply { putBoolean(EXTRA_METERED, metered) })

            if (id == JOB_REGULAR) {
                job.setPeriodic(INTERVAL_MS)
                    .setBackoffCriteria(RETRY_MS, JobInfo.BACKOFF_POLICY_EXPONENTIAL)
                    .setPersisted(true)
            } else {
                for (uri in arrayOf(
                    MediaStore.Images.Media.EXTERNAL_CONTENT_URI,
                    MediaStore.Video.Media.EXTERNAL_CONTENT_URI,
                )) {
                    job.addTriggerContentUri(JobInfo.TriggerContentUri(
                        uri, JobInfo.TriggerContentUri.FLAG_NOTIFY_FOR_DESCENDANTS))
                }
                job.setTriggerContentUpdateDelay(PHOTO_DELAY_MS)
                    .setTriggerContentMaxDelay(PHOTO_MAX_DELAY_MS)
            }

            return job.build()
        }
    }

    // Only accessed on the main thread.
    private val running = HashMap<Int, JobParameters>()

    override fun onStartJob(params: JobParameters): Boolean {
        running[params.jobId] = params

        thread(name = "BackgroundJob") {
            val success = try {
                SharedCore.get(applicationContext).app.runBackground()
            } catch (e: Exception) {
                Log.w(TAG, "Failed to work in the background", e)
                false
            }

            mainExecutor.execute {
                if (!running.remove(params.jobId, params)) {
                    // Android has already stopped it.
                } else if (params.jobId == JOB_PHOTOS) {
                    // This ends the job and waits for the next photo.
                    getSystemService(JobScheduler::class.java).schedule(create(
                        this, JOB_PHOTOS, params.extras.getBoolean(EXTRA_METERED)))
                } else {
                    jobFinished(params, !success)
                }
            }
        }

        return true
    }

    override fun onStopJob(params: JobParameters): Boolean {
        val wasRunning = running.remove(params.jobId) != null
        if (wasRunning && running.isEmpty() && !SharedService.isServing) {
            SharedCore.current?.app?.stopBackground()
        }

        return wasRunning
    }
}
