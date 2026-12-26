/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.os.PersistableBundle
import android.util.Log

/** Copy secrets to the clipboard and remove them again after a while. */
object SecretClipboard {
    private val TAG = SecretClipboard::class.java.simpleName

    private const val LABEL = "MesDrives"
    const val CLEAR_DELAY_MS = 60_000L

    private val handler = Handler(Looper.getMainLooper())
    private val token = Any()

    fun copy(context: Context, secret: String, clearDelayMs: Long = CLEAR_DELAY_MS) {
        val clipboard = context.applicationContext.getSystemService(ClipboardManager::class.java)
        val clip = ClipData.newPlainText(LABEL, secret).apply {
            // Hide the content in Android's clipboard preview.
            description.extras = PersistableBundle().apply {
                putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true)
            }
        }

        clipboard.setPrimaryClip(clip)

        handler.removeCallbacksAndMessages(token)
        handler.postDelayed({ clear(clipboard) }, token, clearDelayMs)
    }

    private fun clear(clipboard: ClipboardManager) {
        // Android does not let us see the clipboard when another app is in the foreground. In that
        // case, clear it anyway because it's more likely than not to still contain the secret.
        try {
            val description = clipboard.primaryClipDescription
            if (description == null || description.label?.toString() == LABEL) {
                clipboard.clearPrimaryClip()
            }
        } catch (e: RuntimeException) {
            // Some manufacturers further restrict what apps in the background can do.
            Log.w(TAG, "Failed to clear clipboard", e)
        }
    }
}
