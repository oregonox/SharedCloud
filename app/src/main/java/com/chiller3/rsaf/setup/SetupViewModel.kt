/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import android.app.Application
import android.util.Log
import androidx.annotation.StringRes
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.chiller3.rsaf.R
import com.chiller3.rsaf.RandomUtils
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.common.CommonFolder
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.extension.toException
import com.chiller3.rsaf.files.FilesException
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.rclone.Authorizer
import com.chiller3.rsaf.rclone.RcloneConfig
import com.chiller3.rsaf.rclone.RcloneProvider
import com.chiller3.rsaf.rclone.RcloneRpc
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class SetupType(val rcloneType: String, val defaultName: String) {
    GOOGLE_DRIVE("drive", "GoogleDrive"),
    KDRIVE("kdrive", "kDrive"),
    FILEN("filen", "Filen"),
    VAULT("crypt", "Coffre"),
    /** A folder in all clouds, which consists of several remotes. */
    COMMON("", "Commun");

    companion object {
        /** Cloud accounts that can be connected again when the session has expired. */
        fun forReconnect(rcloneType: String?): SetupType? =
            entries.find { it != VAULT && it != COMMON && it.rcloneType == rcloneType }
    }
}

data class KdriveInfo(val id: String, val name: String)

data class CommonChoice(
    val cloud: String,
    /** Whether the cloud encrypts everything itself. */
    val isEncrypted: Boolean,
    /** Whether there is already a common folder, for example from another phone. */
    val hasFiles: Boolean,
)

data class VaultPasswords(val password: String, val password2: String) {
    override fun toString(): String = "<passwords>"
}

sealed interface SetupStep {
    data object GoogleDrive : SetupStep

    data object Kdrive : SetupStep

    data class KdriveChoice(val drives: List<KdriveInfo>) : SetupStep

    /** The drive could not be detected and has to be extracted from a pasted URL. */
    data object KdriveUrl : SetupStep

    data object Filen : SetupStep

    data class CommonStart(val choices: List<CommonChoice>) : SetupStep

    data class VaultFolder(val remotes: List<String>) : SetupStep

    /** The passwords can't be verified if [isEmpty] is set. */
    data class VaultExistingPasswords(val isEmpty: Boolean) : SetupStep

    data class VaultNewPasswords(val passwords: VaultPasswords) : SetupStep

    data class VaultConfirm(val passwords: VaultPasswords) : SetupStep

    data class Done(
        val remote: String,
        val canAddVault: Boolean,
        val isCommon: Boolean = false,
    ) : SetupStep
}

/** A failure that has its own message. */
private class SetupException(
    @param:StringRes val messageRes: Int,
    vararg val args: Any,
) : Exception()

/** Secrets are only held in memory. They must never be put in a saved instance state or logged. */
class SetupViewModel(application: Application) : AndroidViewModel(application) {
    companion object {
        private val TAG = SetupViewModel::class.java.simpleName
    }

    private var initialized = false
    private lateinit var type: SetupType
    private var reconnectRemote: String? = null

    /** How the user wants to call the new remote. This is empty for the default name. */
    @Volatile
    var accountName = ""

    // These are accessed by both the main thread and the background operation.
    @Volatile
    private var pendingOptions = emptyMap<String, String>()
    @Volatile
    private var vaultRemote = ""
    @Volatile
    private var vaultFolder = ""
    /** A cloud whose files can be used for checking the passwords. */
    @Volatile
    private var commonExisting: String? = null

    private val _step = MutableStateFlow<SetupStep?>(null)
    val step = _step.asStateFlow()

    private val _loading = MutableStateFlow(false)
    val loading = _loading.asStateFlow()

    private val _error = MutableStateFlow<String?>(null)
    val error = _error.asStateFlow()

    private val _authorizeCmd = MutableStateFlow<String?>(null)
    val authorizeCmd = _authorizeCmd.asStateFlow()

    val isReconnect: Boolean
        get() = reconnectRemote != null

    fun init(type: SetupType, reconnectRemote: String?, vaultRemote: String?) {
        if (initialized) {
            return
        }
        initialized = true

        this.type = type
        this.reconnectRemote = reconnectRemote

        when (type) {
            SetupType.GOOGLE_DRIVE -> _step.update { SetupStep.GoogleDrive }
            SetupType.KDRIVE -> _step.update { SetupStep.Kdrive }
            SetupType.FILEN -> _step.update { SetupStep.Filen }
            SetupType.VAULT -> startVault(vaultRemote)
            SetupType.COMMON -> startCommon()
        }
    }

    private fun runInBackground(block: () -> Unit) {
        if (_loading.value) {
            return
        }
        _loading.update { true }
        _error.update { null }

        viewModelScope.launch {
            try {
                withContext(Dispatchers.IO) {
                    block()
                }
            } catch (e: SetupException) {
                showError(getApplication<Application>().getString(e.messageRes, *e.args))
            } catch (e: Exception) {
                // None of the exceptions contain secrets.
                Log.w(TAG, "Setup operation failed", e)
                showError(e.toFriendlyString(getApplication()))
            } finally {
                _loading.update { false }
            }
        }
    }

    private fun showError(message: String) {
        _error.update { message }
    }

    private fun showError(message: Int) {
        showError(getApplication<Application>().getString(message))
    }

    fun clearError() {
        _error.update { null }
    }

    private fun finishSetup(remote: String) {
        RcloneProvider.notifyRootsChanged(getApplication())

        pendingOptions = emptyMap()

        // Every cloud gets a copy of the common folder.
        if (CommonFolder.members(RcloneRpc.remoteConfigsRaw).isNotEmpty()) {
            CommonSync.request(getApplication())
        }

        _step.update {
            SetupStep.Done(
                remote = remote,
                canAddVault = !isReconnect
                        && (type == SetupType.GOOGLE_DRIVE || type == SetupType.KDRIVE),
                isCommon = type == SetupType.COMMON,
            )
        }
    }

    /** Create or update the remote and make sure that it really works. */
    private fun connect(options: Map<String, String>) {
        val reconnect = reconnectRemote

        if (reconnect != null) {
            reconnectVerified(reconnect, options)
            finishSetup(reconnect)
            return
        }

        val remote = SetupRules.uniqueName(
            accountName.ifEmpty { type.defaultName }, RcloneRpc.remoteNames.asList())

        createVerified(remote, type.rcloneType, options) {
            RcloneRpc.listNames("$remote:")
        }
        finishSetup(remote)
    }

    /** Try the new credentials with a copy, so that the old ones are kept if they don't work. */
    private fun reconnectVerified(remote: String, options: Map<String, String>) {
        val copy = SetupRules.uniqueName(
            remote + SetupRules.TEST_SUFFIX, RcloneRpc.remoteNames.asList())

        try {
            RcloneConfig.copyRemote(remote, copy)
            RcloneRpc.updateRemote(copy, options)
            RcloneRpc.listNames("$copy:")

            // The token may have been refreshed since, so don't just use the options again.
            RcloneConfig.copyRemote(copy, remote)
            // Vaults may keep a reference to the old credentials.
            Rcbridge.rbCacheClearAll(false)
        } finally {
            deleteIfExists(copy)
        }
    }

    /** For cleaning up. This does not throw to not hide the original error. */
    private fun deleteIfExists(remote: String) {
        try {
            if (remote in RcloneRpc.remoteNames) {
                RcloneRpc.deleteRemote(remote)
            }
        } catch (e: Exception) {
            Log.w(TAG, "Failed to delete $remote", e)
        }
    }

    /** Create a remote and delete it again if [verify] fails. */
    private fun createVerified(
        remote: String,
        rcloneType: String,
        options: Map<String, String>,
        verify: () -> Unit,
    ) {
        // Must be outside of the try block so that an existing remote can never be deleted.
        check(remote !in RcloneRpc.remoteNames) { "Remote already exists: $remote" }

        try {
            RcloneRpc.createRemote(remote, rcloneType, options)
            verify()
        } catch (e: Exception) {
            deleteIfExists(remote)
            throw e
        }
    }

    // OAuth.

    fun authorizeGoogleDrive(clientId: String, clientSecret: String) {
        runInBackground {
            val options = mutableMapOf("scope" to "drive")

            // Tokens only work with the client that was used for obtaining them.
            val config = reconnectRemote?.let { RcloneRpc.remoteConfigsRaw[it] }
            val id = config?.get("client_id") ?: clientId
            val secret = config?.get("client_secret") ?: clientSecret

            if (id.isNotEmpty()) {
                options["client_id"] = id
                options["client_secret"] = secret
            }

            pendingOptions = options
            _authorizeCmd.update { Authorizer.buildCmd(type.rcloneType, id, secret) }
        }
    }

    fun authorizeKdrive() {
        clearError()
        pendingOptions = emptyMap()
        _authorizeCmd.update { Authorizer.buildCmd(type.rcloneType) }
    }

    fun onAuthorizeCancelled() {
        _authorizeCmd.update { null }
    }

    fun onAuthorizeFailed(message: String) {
        _authorizeCmd.update { null }
        showError(friendlyMessage(getApplication(), message))
    }

    fun onAuthorizeToken(token: String) {
        _authorizeCmd.update { null }
        pendingOptions = pendingOptions + ("token" to token)

        if (type == SetupType.KDRIVE && !isReconnect) {
            detectKdrive(token)
        } else {
            runInBackground { connect(pendingOptions) }
        }
    }

    // kDrive.

    private fun detectKdrive(token: String) {
        runInBackground {
            val drives = try {
                val error = RbError()
                val list = Rcbridge.rbKdriveListDrives(token, error)
                    ?: throw error.toException("rbKdriveListDrives")

                List(list.size().toInt()) {
                    val drive = list.get(it.toLong())
                    KdriveInfo(drive.id, drive.name)
                }
            } catch (e: Exception) {
                // The user can still paste the URL.
                Log.w(TAG, "Failed to detect kDrives", e)
                emptyList()
            }

            when (drives.size) {
                0 -> _step.update { SetupStep.KdriveUrl }
                1 -> {
                    try {
                        connect(pendingOptions + ("drive_id" to drives[0].id))
                    } catch (e: Exception) {
                        // Allow the user to choose another drive.
                        _step.update { SetupStep.KdriveUrl }
                        throw e
                    }
                }
                else -> _step.update { SetupStep.KdriveChoice(drives) }
            }
        }
    }

    fun connectKdrive(driveId: String) {
        runInBackground { connect(pendingOptions + ("drive_id" to driveId)) }
    }

    // Filen.

    fun connectFilen(email: String, password: String, twoFactorCode: String, apiKey: String) {
        runInBackground {
            val key = apiKey.ifEmpty {
                val error = RbError()
                val result = Rcbridge.rbFilenLogin(email, password, twoFactorCode, error)
                    ?: throw error.toException("rbFilenLogin")
                result.value
            }

            connect(mapOf("email" to email, "password" to password, "api_key" to key))
        }
    }

    // Vault.

    private fun startVault(remote: String?) {
        runInBackground {
            val supported = setOf(
                SetupType.GOOGLE_DRIVE.rcloneType,
                SetupType.KDRIVE.rcloneType,
            )
            val remotes = RcloneRpc.remoteConfigsRaw
                .filter { it.value["type"] in supported }
                .keys
                .filter { remote == null || it == remote }
                .sorted()

            _step.update { SetupStep.VaultFolder(remotes) }
        }
    }

    /** List the names in the (encrypted) folder or return null if it does not exist. */
    private fun listVaultFolder(): List<String>? =
        CommonFolder.listNames("$vaultRemote:$vaultFolder")

    fun chooseVaultFolder(remote: String, folder: String, existing: Boolean) {
        runInBackground {
            vaultRemote = remote
            vaultFolder = folder

            val names = listVaultFolder()

            if (existing) {
                if (names == null) {
                    throw SetupException(R.string.setup_vault_error_not_found)
                }
                _step.update { SetupStep.VaultExistingPasswords(names.isEmpty()) }
            } else if (!names.isNullOrEmpty()) {
                // Never mix files that were encrypted with different passwords.
                throw SetupException(R.string.setup_vault_error_not_empty)
            } else {
                val passwords = VaultPasswords(generatePassword(), generatePassword())
                _step.update { SetupStep.VaultNewPasswords(passwords) }
            }
        }
    }

    private fun generatePassword() =
        RandomUtils.generatePassword(SetupRules.PASSWORD_LENGTH, SetupRules.PASSWORD_ALPHABET)

    fun showVaultConfirm(passwords: VaultPasswords) {
        clearError()
        _step.update { SetupStep.VaultConfirm(passwords) }
    }

    fun showVaultPasswords(passwords: VaultPasswords) {
        clearError()
        _step.update { SetupStep.VaultNewPasswords(passwords) }
    }

    /** All other crypt options are intentionally left at their default. */
    private fun vaultOptions(passwords: VaultPasswords) = buildMap {
        put("remote", "$vaultRemote:$vaultFolder")
        put("password", passwords.password)
        // Vaults created elsewhere might not have one.
        if (passwords.password2.isNotEmpty()) {
            put("password2", passwords.password2)
        }
    }

    private fun vaultName() = SetupRules.uniqueName(
        "${type.defaultName}-$vaultRemote",
        RcloneRpc.remoteNames.asList(),
    )

    fun createVault(passwords: VaultPasswords, lastChars: String, lastChars2: String) {
        if (!SetupRules.isSavedPassword(passwords.password, lastChars)
                || !SetupRules.isSavedPassword(passwords.password2, lastChars2)) {
            showError(R.string.setup_vault_error_confirm)
            return
        }

        if (type == SetupType.COMMON) {
            runInBackground { createCommon(passwords) }
            return
        }

        runInBackground {
            val remote = vaultName()

            createVerified(remote, type.rcloneType, vaultOptions(passwords)) {
                RcloneRpc.mkdir("$remote:")
            }
            finishSetup(remote)
        }
    }

    fun openVault(passwords: VaultPasswords, isEmpty: Boolean) {
        if (type == SetupType.COMMON) {
            runInBackground { createCommon(passwords) }
            return
        }

        runInBackground {
            val remote = vaultName()

            createVerified(remote, type.rcloneType, vaultOptions(passwords)) {
                // rclone skips names that it can't decrypt.
                if (RcloneRpc.listNames("$remote:").isEmpty() && !isEmpty) {
                    throw SetupException(R.string.setup_vault_error_wrong)
                }
            }
            finishSetup(remote)
        }
    }

    // Common folder.

    private fun startCommon() {
        runInBackground {
            val configs = RcloneRpc.remoteConfigsRaw
            check(CommonFolder.members(configs).isEmpty()) { "Common folder already exists" }

            val choices = CommonFolder.clouds(configs).map { cloud ->
                val hasFiles = try {
                    CommonFolder.hasFiles(cloud)
                } catch (e: Exception) {
                    // Without knowing this, files with different passwords could be mixed.
                    Log.w(TAG, "Failed to check $cloud", e)
                    throw SetupException(
                        R.string.common_error_cloud,
                        cloud,
                        e.toFriendlyString(getApplication()),
                    )
                }

                CommonChoice(cloud, CommonFolder.isEncrypted(cloud), hasFiles)
            }

            _step.update { SetupStep.CommonStart(choices.sortedByDescending { it.hasFiles }) }
        }
    }

    fun chooseCommonCloud(cloud: String, choices: List<CommonChoice>) {
        clearError()
        vaultRemote = cloud
        // The chosen one does not need another remote for checking the passwords.
        commonExisting = choices
            .filter { it.hasFiles && !it.isEncrypted }
            .maxByOrNull { it.cloud == cloud }
            ?.cloud

        _step.update {
            if (commonExisting != null) {
                SetupStep.VaultExistingPasswords(false)
            } else {
                SetupStep.VaultNewPasswords(VaultPasswords(generatePassword(), generatePassword()))
            }
        }
    }

    private fun createCommon(passwords: VaultPasswords) {
        val cloud = vaultRemote
        val existing = commonExisting
        val remote = CommonFolder.remoteName(cloud)

        Preferences(getApplication()).resetCommon()

        val options =
            CommonFolder.options(cloud, true, passwords.password, passwords.password2)
        try {
            createVerified(remote, CommonFolder.type(cloud), options) {
                if (existing == cloud) {
                    // rclone skips names that it can't decrypt.
                    if (RcloneRpc.listNames("$remote:").isEmpty()) {
                        throw SetupException(R.string.setup_vault_error_wrong)
                    }
                } else if (existing != null) {
                    try {
                        CommonFolder.addCopy(existing)
                    } catch (_: FilesException) {
                        throw SetupException(R.string.setup_vault_error_wrong)
                    }
                }

                RcloneRpc.mkdir("$remote:${CommonFolder.FILES}")
            }
        } catch (e: Exception) {
            // There must not be a copy without the original.
            CommonFolder.remove()
            throw e
        }

        finishSetup(remote)
    }
}
