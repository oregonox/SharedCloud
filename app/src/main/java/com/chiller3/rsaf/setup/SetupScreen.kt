/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.os.Build
import android.widget.Toast
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearWavyProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedSecureTextField
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.ScaffoldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.R
import com.chiller3.rsaf.files.FilesActivity
import com.chiller3.rsaf.settings.AuthorizeDialog
import com.chiller3.rsaf.ui.AppScreen
import com.chiller3.rsaf.ui.PreferenceDefaults
import com.chiller3.rsaf.ui.theme.Icons

@Composable
fun SetupScreen(
    type: SetupType,
    reconnectRemote: String?,
    vaultRemote: String?,
    onAddVault: (String) -> Unit,
    onExit: () -> Unit,
    viewModel: SetupViewModel = viewModel(),
) {
    viewModel.init(type, reconnectRemote, vaultRemote)

    val step by viewModel.step.collectAsStateWithLifecycle()
    val loading by viewModel.loading.collectAsStateWithLifecycle()
    val error by viewModel.error.collectAsStateWithLifecycle()
    val authorizeCmd by viewModel.authorizeCmd.collectAsStateWithLifecycle()

    AppScreen(
        title = { Text(text = reconnectRemote ?: setupTitle(type)) },
        onBack = onExit,
        backIsExit = true,
        contentWindowInsets = ScaffoldDefaults.contentWindowInsets.union(WindowInsets.ime),
    ) { params ->
        // The key resets the scroll position when the step changes.
        key(step) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .verticalScroll(rememberScrollState())
                    .padding(params.contentPadding)
                    .padding(PreferenceDefaults.HorizontalPadding),
                contentAlignment = Alignment.TopCenter,
            ) {
                Column(
                    modifier = Modifier.widthIn(max = PreferenceDefaults.MaxWidth).fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(16.dp),
                ) {
                    error?.let {
                        Text(
                            text = it,
                            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Assertive },
                            color = MaterialTheme.colorScheme.error,
                        )
                    }

                    if (loading) {
                        Text(text = stringResource(R.string.setup_loading))
                        LinearWavyProgressIndicator(modifier = Modifier.fillMaxWidth())
                    }

                    when (val s = step) {
                        null -> {}
                        SetupStep.GoogleDrive -> GoogleDriveStep(viewModel, !loading)
                        SetupStep.Kdrive -> KdriveStep(viewModel, !loading)
                        is SetupStep.KdriveChoice -> KdriveChoiceStep(viewModel, !loading, s.drives)
                        SetupStep.KdriveUrl -> KdriveUrlStep(viewModel, !loading)
                        SetupStep.Filen -> FilenStep(viewModel, !loading)
                        is SetupStep.CommonStart ->
                            CommonStartStep(viewModel, !loading, s.choices)
                        is SetupStep.VaultFolder -> VaultFolderStep(viewModel, !loading, s.remotes)
                        is SetupStep.VaultExistingPasswords ->
                            VaultExistingPasswordsStep(viewModel, !loading, s.isEmpty)
                        is SetupStep.VaultNewPasswords ->
                            VaultNewPasswordsStep(viewModel, s.passwords)
                        is SetupStep.VaultConfirm ->
                            VaultConfirmStep(viewModel, !loading, s.passwords)
                        is SetupStep.Done -> DoneStep(s, onAddVault, onExit)
                    }
                }
            }
        }
    }

    authorizeCmd?.let { cmd ->
        AuthorizeDialog(
            cmd = cmd,
            onReceive = viewModel::onAuthorizeToken,
            onDismiss = viewModel::onAuthorizeCancelled,
            onError = viewModel::onAuthorizeFailed,
        )
    }
}

@Composable
private fun setupTitle(type: SetupType) = when (type) {
    SetupType.GOOGLE_DRIVE -> stringResource(R.string.setup_google_name)
    SetupType.KDRIVE -> stringResource(R.string.setup_kdrive_name)
    SetupType.FILEN -> stringResource(R.string.setup_filen_name)
    SetupType.VAULT -> stringResource(R.string.setup_vault_name)
    SetupType.COMMON -> stringResource(R.string.common_title)
}

private fun openUrl(context: Context, url: String) {
    try {
        context.startActivity(Intent(Intent.ACTION_VIEW, url.toUri()))
    } catch (_: ActivityNotFoundException) {
        Toast.makeText(context, R.string.alert_browser_not_found, Toast.LENGTH_LONG).show()
    }
}

@Composable
private fun GuideButton(anchor: String) {
    val context = LocalContext.current

    TextButton(onClick = { openUrl(context, "${BuildConfig.GUIDE_URL}#$anchor") }) {
        Text(text = stringResource(R.string.setup_open_guide))
    }
}

@Composable
private fun InputField(
    state: TextFieldState,
    label: String,
    enabled: Boolean,
    helper: String? = null,
    isError: Boolean = false,
    keyboardType: KeyboardType = KeyboardType.Text,
) {
    OutlinedTextField(
        state = state,
        modifier = Modifier.fillMaxWidth(),
        enabled = enabled,
        label = { Text(text = label) },
        supportingText = helper?.let { { Text(text = it) } },
        isError = isError,
        keyboardOptions = KeyboardOptions(
            capitalization = KeyboardCapitalization.None,
            autoCorrectEnabled = false,
            keyboardType = keyboardType,
        ),
        lineLimits = TextFieldLineLimits.SingleLine,
    )
}

@Composable
private fun PasswordField(state: TextFieldState, label: String, enabled: Boolean) {
    var visible by remember { mutableStateOf(false) }

    OutlinedSecureTextField(
        state = state,
        modifier = Modifier.fillMaxWidth(),
        enabled = enabled,
        label = { Text(text = label) },
        trailingIcon = {
            IconButton(onClick = { visible = !visible }) {
                @SuppressLint("PrivateResource")
                Icon(
                    imageVector = if (visible) Icons.VisibilityOff else Icons.Visibility,
                    contentDescription = stringResource(
                        com.google.android.material.R.string.password_toggle_content_description,
                    ),
                )
            }
        },
        textObfuscationMode = if (visible) {
            TextObfuscationMode.Visible
        } else {
            TextObfuscationMode.System
        },
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
    )
}

/** State for secrets. Unlike [rememberTextFieldState], this is never written to disk. */
@Composable
private fun rememberSecretState() = remember { TextFieldState() }

private val TextFieldState.string: String
    get() = text.toString()

private val TextFieldState.trimmed: String
    get() = text.toString().trim()

@Composable
private fun RadioRow(selected: Boolean, enabled: Boolean, label: String, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .selectable(
                selected = selected,
                enabled = enabled,
                role = Role.RadioButton,
                onClick = onClick,
            )
            .padding(vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(selected = selected, onClick = null, enabled = enabled)
        Text(text = label)
    }
}

/** Several accounts of the same cloud can be connected, so they can have their own name. */
@Composable
private fun AccountNameField(viewModel: SetupViewModel, enabled: Boolean, type: SetupType) {
    if (viewModel.isReconnect) {
        return
    }

    val name = rememberTextFieldState(viewModel.accountName)
    val valid = SetupRules.isValidAccountName(name.trimmed)

    LaunchedEffect(name.trimmed) {
        viewModel.accountName = if (valid) name.trimmed else ""
    }

    InputField(
        state = name,
        label = stringResource(R.string.setup_account_name),
        enabled = enabled,
        helper = stringResource(R.string.setup_account_name_helper, setupTitle(type)),
        isError = !valid,
    )
}

@Composable
private fun GoogleDriveStep(viewModel: SetupViewModel, enabled: Boolean) {
    val clientId = rememberTextFieldState()
    val clientSecret = rememberSecretState()
    val valid = SetupRules.isValidGoogleClient(clientId.trimmed, clientSecret.trimmed)

    Text(text = stringResource(R.string.setup_google_intro))
    AccountNameField(viewModel, enabled, SetupType.GOOGLE_DRIVE)

    // The existing client is reused when reconnecting.
    if (!viewModel.isReconnect) {
        Text(text = stringResource(R.string.setup_google_client_desc))
        GuideButton("google")
        InputField(
            state = clientId,
            label = stringResource(R.string.setup_google_client_id),
            enabled = enabled,
            helper = stringResource(R.string.setup_google_client_id_helper),
            // The secret is usually entered after the ID, so it may still be missing.
            isError = !SetupRules.isValidGoogleClientId(clientId.trimmed)
                    || (clientId.trimmed.isEmpty() && clientSecret.trimmed.isNotEmpty()),
        )
        PasswordField(
            state = clientSecret,
            label = stringResource(R.string.setup_google_client_secret),
            enabled = enabled,
        )
    }

    Button(
        onClick = { viewModel.authorizeGoogleDrive(clientId.trimmed, clientSecret.trimmed) },
        enabled = enabled && valid,
    ) {
        Text(text = stringResource(R.string.setup_sign_in))
    }
}

@Composable
private fun KdriveStep(viewModel: SetupViewModel, enabled: Boolean) {
    Text(text = stringResource(R.string.setup_kdrive_intro))
    AccountNameField(viewModel, enabled, SetupType.KDRIVE)

    Button(onClick = viewModel::authorizeKdrive, enabled = enabled) {
        Text(text = stringResource(R.string.setup_sign_in))
    }
}

@Composable
private fun KdriveChoiceStep(
    viewModel: SetupViewModel,
    enabled: Boolean,
    drives: List<KdriveInfo>,
) {
    var selected by rememberSaveable { mutableStateOf(drives.first().id) }

    Text(text = stringResource(R.string.setup_kdrive_choose))

    Column {
        for (drive in drives) {
            RadioRow(
                selected = drive.id == selected,
                enabled = enabled,
                label = drive.name.ifEmpty { drive.id },
                onClick = { selected = drive.id },
            )
        }
    }

    Button(onClick = { viewModel.connectKdrive(selected) }, enabled = enabled) {
        Text(text = stringResource(R.string.dialog_action_next))
    }
}

@Composable
private fun KdriveUrlStep(viewModel: SetupViewModel, enabled: Boolean) {
    val url = rememberTextFieldState()
    val driveId = SetupRules.extractKdriveId(url.string)

    Text(text = stringResource(R.string.setup_kdrive_url_desc))

    InputField(
        state = url,
        label = stringResource(R.string.setup_kdrive_url),
        enabled = enabled,
        helper = if (driveId != null) {
            stringResource(R.string.setup_kdrive_url_found, driveId)
        } else {
            stringResource(R.string.setup_kdrive_url_helper)
        },
        isError = url.text.isNotEmpty() && driveId == null,
        keyboardType = KeyboardType.Uri,
    )

    Button(
        onClick = { viewModel.connectKdrive(driveId!!) },
        enabled = enabled && driveId != null,
    ) {
        Text(text = stringResource(R.string.dialog_action_next))
    }
}

@Composable
private fun FilenStep(viewModel: SetupViewModel, enabled: Boolean) {
    val email = rememberTextFieldState()
    val password = rememberSecretState()
    val twoFactorCode = rememberSecretState()
    val apiKey = rememberSecretState()
    var useApiKey by rememberSaveable { mutableStateOf(false) }

    Text(text = stringResource(R.string.setup_filen_intro))
    AccountNameField(viewModel, enabled, SetupType.FILEN)

    InputField(
        state = email,
        label = stringResource(R.string.setup_filen_email),
        enabled = enabled,
        keyboardType = KeyboardType.Email,
    )
    PasswordField(
        state = password,
        label = stringResource(R.string.setup_filen_password),
        enabled = enabled,
    )

    if (useApiKey) {
        PasswordField(
            state = apiKey,
            label = stringResource(R.string.setup_filen_api_key),
            enabled = enabled,
        )
    } else {
        InputField(
            state = twoFactorCode,
            label = stringResource(R.string.setup_filen_2fa),
            enabled = enabled,
            helper = stringResource(R.string.setup_filen_2fa_helper),
            keyboardType = KeyboardType.Number,
        )
    }

    Button(
        onClick = {
            viewModel.connectFilen(
                email = email.trimmed,
                password = password.string,
                twoFactorCode = twoFactorCode.string.filterNot { it.isWhitespace() },
                apiKey = if (useApiKey) apiKey.trimmed else "",
            )
        },
        enabled = enabled
                && email.trimmed.isNotEmpty()
                && password.text.isNotEmpty()
                && (!useApiKey || apiKey.trimmed.isNotEmpty()),
    ) {
        Text(text = stringResource(R.string.setup_connect))
    }

    TextButton(onClick = { useApiKey = !useApiKey }, enabled = enabled) {
        Text(
            text = stringResource(
                if (useApiKey) {
                    R.string.setup_filen_use_login
                } else {
                    R.string.setup_filen_use_api_key
                }
            )
        )
    }
}

@Composable
private fun CommonStartStep(
    viewModel: SetupViewModel,
    enabled: Boolean,
    choices: List<CommonChoice>,
) {
    if (choices.isEmpty()) {
        Text(
            text = stringResource(R.string.common_no_clouds),
            color = MaterialTheme.colorScheme.error,
        )
        return
    }

    Text(text = stringResource(R.string.common_intro))
    for (choice in choices) {
        Text(
            text = stringResource(
                if (choice.isEncrypted) {
                    R.string.common_cloud_plain
                } else {
                    R.string.common_cloud_encrypted
                },
                choice.cloud,
            ),
        )
    }

    if (choices.any { it.hasFiles }) {
        Text(
            text = stringResource(
                R.string.common_existing,
                choices.filter { it.hasFiles }.joinToString { it.cloud },
            ),
            fontWeight = FontWeight.Bold,
        )
    }

    var cloud by rememberSaveable { mutableStateOf(choices.first().cloud) }

    if (choices.size > 1) {
        Text(text = stringResource(R.string.common_choose_main))
        Column {
            for (choice in choices) {
                RadioRow(
                    selected = choice.cloud == cloud,
                    enabled = enabled,
                    label = choice.cloud,
                    onClick = { cloud = choice.cloud },
                )
            }
        }
    }

    Button(onClick = { viewModel.chooseCommonCloud(cloud, choices) }, enabled = enabled) {
        Text(text = stringResource(R.string.dialog_action_next))
    }
}

@Composable
private fun VaultFolderStep(viewModel: SetupViewModel, enabled: Boolean, remotes: List<String>) {
    Text(text = stringResource(R.string.setup_vault_intro))

    if (remotes.isEmpty()) {
        Text(
            text = stringResource(R.string.setup_vault_no_remotes),
            color = MaterialTheme.colorScheme.error,
        )
        return
    }

    var remote by rememberSaveable { mutableStateOf(remotes.first()) }
    var existing by rememberSaveable { mutableStateOf(false) }
    val folder = rememberTextFieldState(SetupRules.DEFAULT_VAULT_FOLDER)
    val valid = SetupRules.isValidFolder(folder.string)

    Column {
        for (name in remotes) {
            RadioRow(
                selected = name == remote,
                enabled = enabled,
                label = name,
                onClick = { remote = name },
            )
        }
    }

    InputField(
        state = folder,
        label = stringResource(R.string.setup_vault_folder),
        enabled = enabled,
        isError = !valid,
    )

    Column {
        RadioRow(
            selected = !existing,
            enabled = enabled,
            label = stringResource(R.string.setup_vault_new),
            onClick = { existing = false },
        )
        RadioRow(
            selected = existing,
            enabled = enabled,
            label = stringResource(R.string.setup_vault_existing),
            onClick = { existing = true },
        )
    }

    Button(
        onClick = { viewModel.chooseVaultFolder(remote, folder.string, existing) },
        enabled = enabled && valid,
    ) {
        Text(text = stringResource(R.string.dialog_action_next))
    }
}

@Composable
private fun VaultExistingPasswordsStep(
    viewModel: SetupViewModel,
    enabled: Boolean,
    isEmpty: Boolean,
) {
    val password = rememberSecretState()
    val password2 = rememberSecretState()

    Text(text = stringResource(R.string.setup_vault_existing_desc))
    if (isEmpty) {
        Text(
            text = stringResource(R.string.setup_vault_existing_empty),
            color = MaterialTheme.colorScheme.error,
        )
    }

    PasswordField(
        state = password,
        label = stringResource(R.string.setup_vault_password),
        enabled = enabled,
    )
    PasswordField(
        state = password2,
        label = stringResource(R.string.setup_vault_password2),
        enabled = enabled,
    )

    Button(
        onClick = {
            viewModel.openVault(VaultPasswords(password.string, password2.string), isEmpty)
        },
        enabled = enabled && password.text.isNotEmpty(),
    ) {
        Text(text = stringResource(R.string.setup_connect))
    }
}

@Composable
private fun PasswordDisplay(label: String, password: String) {
    val context = LocalContext.current

    Column {
        Text(text = label, style = MaterialTheme.typography.labelLarge)
        Text(
            text = password,
            fontFamily = FontFamily.Monospace,
            style = MaterialTheme.typography.titleMedium,
        )
        TextButton(
            onClick = {
                SecretClipboard.copy(context, password)

                // Newer versions of Android already show something.
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
                    Toast.makeText(context, R.string.setup_copied, Toast.LENGTH_SHORT).show()
                }
            },
        ) {
            Text(text = stringResource(android.R.string.copy))
        }
    }
}

@Composable
private fun VaultNewPasswordsStep(viewModel: SetupViewModel, passwords: VaultPasswords) {
    var understood by rememberSaveable { mutableStateOf(false) }

    Text(
        text = stringResource(R.string.setup_vault_warning),
        color = MaterialTheme.colorScheme.error,
        fontWeight = FontWeight.Bold,
    )
    Text(text = stringResource(R.string.setup_vault_save_desc))

    PasswordDisplay(stringResource(R.string.setup_vault_password), passwords.password)
    PasswordDisplay(stringResource(R.string.setup_vault_password2), passwords.password2)

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .toggleable(
                value = understood,
                role = Role.Checkbox,
                onValueChange = { understood = it },
            )
            .padding(vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Checkbox(checked = understood, onCheckedChange = null)
        Text(text = stringResource(R.string.setup_vault_understood))
    }

    Button(onClick = { viewModel.showVaultConfirm(passwords) }, enabled = understood) {
        Text(text = stringResource(R.string.dialog_action_next))
    }
}

@Composable
private fun VaultConfirmStep(
    viewModel: SetupViewModel,
    enabled: Boolean,
    passwords: VaultPasswords,
) {
    val lastChars = rememberSecretState()
    val lastChars2 = rememberSecretState()

    Text(text = stringResource(R.string.setup_vault_confirm_desc, SetupRules.CONFIRM_LENGTH))

    InputField(
        state = lastChars,
        label = stringResource(R.string.setup_vault_password),
        enabled = enabled,
        keyboardType = KeyboardType.Password,
    )
    InputField(
        state = lastChars2,
        label = stringResource(R.string.setup_vault_password2),
        enabled = enabled,
        keyboardType = KeyboardType.Password,
    )

    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(
            onClick = { viewModel.showVaultPasswords(passwords) },
            enabled = enabled,
        ) {
            Text(text = stringResource(R.string.dialog_action_back))
        }
        Button(
            onClick = {
                viewModel.createVault(passwords, lastChars.trimmed, lastChars2.trimmed)
            },
            enabled = enabled && lastChars.text.isNotEmpty() && lastChars2.text.isNotEmpty(),
        ) {
            Text(text = stringResource(R.string.setup_vault_create))
        }
    }
}

@Composable
private fun DoneStep(step: SetupStep.Done, onAddVault: (String) -> Unit, onExit: () -> Unit) {
    val context = LocalContext.current

    Text(
        text = if (step.isCommon) {
            stringResource(R.string.common_done_title)
        } else {
            stringResource(R.string.setup_done_title, step.remote)
        },
        style = MaterialTheme.typography.titleLarge,
    )
    Text(
        text = stringResource(if (step.isCommon) {
            R.string.common_done_desc
        } else {
            R.string.setup_done_desc
        }),
    )

    Button(
        onClick = {
            context.startActivity(if (step.isCommon) {
                FilesActivity.createCommonIntent(context)
            } else {
                FilesActivity.createIntent(context, step.remote)
            })
        },
    ) {
        Text(text = stringResource(R.string.setup_done_open))
    }

    if (step.canAddVault) {
        OutlinedButton(onClick = { onAddVault(step.remote) }) {
            Text(text = stringResource(R.string.setup_vault_name))
        }
    }

    TextButton(onClick = onExit) {
        Text(text = stringResource(R.string.setup_done_finish))
    }
}
