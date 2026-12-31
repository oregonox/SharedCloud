/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.app.Activity
import android.content.ContentResolver
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.util.Log
import android.widget.Toast
import androidx.core.content.IntentCompat
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.files.FilesActivity

/**
 * Receives what the user shares with this app. This shows nothing because it runs in the task of
 * the other app.
 */
class ReceiveActivity : Activity() {
    companion object {
        private val TAG = ReceiveActivity::class.java.simpleName
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        try {
            forward()
        } catch (e: RuntimeException) {
            // The other app may have sent anything, or it has forgotten to grant the access.
            Log.w(TAG, "Failed to receive something", e)
            Toast.makeText(this, R.string.shared_error_receive, Toast.LENGTH_LONG).show()
        }

        finish()
    }

    private fun forward() {
        if (Preferences(this).classicFiles) {
            Toast.makeText(this, R.string.shared_error_classic, Toast.LENGTH_LONG).show()
            return
        }

        val uris = when (intent.action) {
            Intent.ACTION_SEND -> listOfNotNull(
                IntentCompat.getParcelableExtra(intent, Intent.EXTRA_STREAM, Uri::class.java))
            Intent.ACTION_SEND_MULTIPLE -> IntentCompat.getParcelableArrayListExtra(
                intent, Intent.EXTRA_STREAM, Uri::class.java)?.filterNotNull() ?: emptyList()
            else -> return
        }.filter { it.scheme == ContentResolver.SCHEME_CONTENT }
        val text = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
        val name = intent.getCharSequenceExtra(Intent.EXTRA_SUBJECT)?.toString()

        if (uris.isEmpty() && text.isNullOrBlank()) {
            throw IllegalArgumentException("Nothing was sent")
        }
        // A picture often comes with a text that nobody needs as a file.
        startActivity(FilesActivity.createReceiveIntent(
            this, uris, text.takeIf { uris.isEmpty() }, name))
    }
}
