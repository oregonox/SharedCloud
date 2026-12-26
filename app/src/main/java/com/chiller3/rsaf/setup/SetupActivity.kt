/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import android.content.Context
import android.content.Intent
import androidx.compose.runtime.Composable
import com.chiller3.rsaf.BaseActivity
import com.chiller3.rsaf.ui.theme.AppTheme

/** Guided setup for the supported cloud accounts and for encrypted folders. */
class SetupActivity : BaseActivity() {
    companion object {
        private const val EXTRA_TYPE = "type"
        private const val EXTRA_RECONNECT_REMOTE = "reconnect_remote"
        private const val EXTRA_VAULT_REMOTE = "vault_remote"

        fun createIntent(
            context: Context,
            type: SetupType,
            reconnectRemote: String? = null,
            vaultRemote: String? = null,
        ) = Intent(context, SetupActivity::class.java).apply {
            putExtra(EXTRA_TYPE, type.name)
            putExtra(EXTRA_RECONNECT_REMOTE, reconnectRemote)
            putExtra(EXTRA_VAULT_REMOTE, vaultRemote)
        }
    }

    // Passwords are typed in and shown here.
    override val alwaysSecure = true

    @Composable
    override fun ActivityContent() {
        AppTheme {
            SetupScreen(
                type = SetupType.valueOf(intent.getStringExtra(EXTRA_TYPE)!!),
                reconnectRemote = intent.getStringExtra(EXTRA_RECONNECT_REMOTE),
                vaultRemote = intent.getStringExtra(EXTRA_VAULT_REMOTE),
                onAddVault = { remote ->
                    startActivity(createIntent(this, SetupType.VAULT, vaultRemote = remote))
                    finish()
                },
                onExit = ::finish,
            )
        }
    }
}
