/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import androidx.activity.viewModels
import androidx.compose.runtime.Composable
import com.chiller3.rsaf.BaseActivity
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.rclone.KeepAliveService
import com.chiller3.rsaf.settings.SettingsActivity
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupType
import com.chiller3.rsaf.shared.SharedPage
import com.chiller3.rsaf.ui.theme.AppTheme

/** The file explorer, which is what the user sees when opening the app. */
class FilesActivity : BaseActivity() {
    companion object {
        private const val EXTRA_REMOTE = "remote"
        private const val EXTRA_COMMON = "common"
        private const val EXTRA_RECEIVED = "received"

        /** Go back to the file explorer, optionally showing the contents of a remote. */
        fun createIntent(context: Context, remote: String? = null) =
            Intent(context, FilesActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                putExtra(EXTRA_REMOTE, remote)
            }

        /** Go back to the file explorer and show the common folder. */
        fun createCommonIntent(context: Context) =
            createIntent(context).putExtra(EXTRA_COMMON, true)

        /** Let the user choose where to save something from another app. */
        fun createReceiveIntent(context: Context, uris: List<Uri>, text: String?, name: String?) =
            createIntent(context).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                putExtra(EXTRA_RECEIVED, true)
                putExtra(Intent.EXTRA_TEXT, text)
                putExtra(Intent.EXTRA_SUBJECT, name)
                // The permissions are only granted for what is in here.
                clipData = uris.firstOrNull()?.let { first ->
                    ClipData.newRawUri(null, first).apply {
                        uris.drop(1).forEach { addItem(ClipData.Item(it)) }
                    }
                }
            }
    }

    private val viewModel: FilesViewModel by viewModels()

    /** The interface that is also used on Windows. The view model is only used without it. */
    private var page: SharedPage? = null
    private var hidesFromScreenshots = false

    override val alwaysSecure: Boolean
        get() = hidesFromScreenshots

    override fun onCreate(savedInstanceState: Bundle?) {
        if (!Preferences(this).classicFiles) {
            page = SharedPage(this, ::hideFromScreenshots)
        }

        super.onCreate(savedInstanceState)

        page?.onCreate()
        KeepAliveService.startWithScanOnce(this)

        if (savedInstanceState == null) {
            openRemote(intent)
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)

        openRemote(intent)
    }

    override fun onResume() {
        super.onResume()

        if ((page == null) != Preferences(this).classicFiles) {
            // The user has chosen the other interface in the settings.
            recreate()
            return
        }
        page?.onResume()
    }

    override fun onDestroy() {
        super.onDestroy()

        page?.onDestroy()
    }

    private fun hideFromScreenshots(hide: Boolean) {
        hidesFromScreenshots = hide
        // This updates the window.
        onWindowFocusChanged(hasWindowFocus())
    }

    private fun openRemote(intent: Intent) {
        page?.let {
            if (intent.getBooleanExtra(EXTRA_RECEIVED, false)) {
                val clip = intent.clipData
                it.receive(
                    (0 until (clip?.itemCount ?: 0)).mapNotNull { i -> clip?.getItemAt(i)?.uri },
                    intent.getStringExtra(Intent.EXTRA_TEXT),
                    intent.getStringExtra(Intent.EXTRA_SUBJECT),
                )
                return
            }
            it.open(intent.getStringExtra(EXTRA_REMOTE), intent.getBooleanExtra(EXTRA_COMMON, false))
            return
        }

        if (intent.getBooleanExtra(EXTRA_COMMON, false)) {
            viewModel.openCommon()
        } else {
            intent.getStringExtra(EXTRA_REMOTE)?.let(viewModel::openRemote)
        }
    }

    @Composable
    override fun ActivityContent() {
        page?.let {
            it.Content()
            return
        }

        AppTheme {
            FilesScreen(
                viewModel = viewModel,
                onCreateCommon = {
                    startActivity(SetupActivity.createIntent(this, SetupType.COMMON))
                },
                onSettings = { startActivity(Intent(this, SettingsActivity::class.java)) },
            )
        }
    }
}
