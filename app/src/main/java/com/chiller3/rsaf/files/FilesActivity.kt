/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.activity.viewModels
import androidx.compose.runtime.Composable
import com.chiller3.rsaf.BaseActivity
import com.chiller3.rsaf.rclone.KeepAliveService
import com.chiller3.rsaf.settings.SettingsActivity
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupType
import com.chiller3.rsaf.ui.theme.AppTheme

/** The file explorer, which is what the user sees when opening the app. */
class FilesActivity : BaseActivity() {
    companion object {
        private const val EXTRA_REMOTE = "remote"
        private const val EXTRA_COMMON = "common"

        /** Go back to the file explorer, optionally showing the contents of a remote. */
        fun createIntent(context: Context, remote: String? = null) =
            Intent(context, FilesActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                putExtra(EXTRA_REMOTE, remote)
            }

        /** Go back to the file explorer and show the common folder. */
        fun createCommonIntent(context: Context) =
            createIntent(context).putExtra(EXTRA_COMMON, true)
    }

    private val viewModel: FilesViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        KeepAliveService.startWithScanOnce(this)

        if (savedInstanceState == null) {
            openRemote(intent)
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)

        openRemote(intent)
    }

    private fun openRemote(intent: Intent) {
        if (intent.getBooleanExtra(EXTRA_COMMON, false)) {
            viewModel.openCommon()
        } else {
            intent.getStringExtra(EXTRA_REMOTE)?.let(viewModel::openRemote)
        }
    }

    @Composable
    override fun ActivityContent() {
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
