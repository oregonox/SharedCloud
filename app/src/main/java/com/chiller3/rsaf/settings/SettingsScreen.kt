/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.settings

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.res.Configuration
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.tooling.preview.Preview
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.Logcat
import com.chiller3.rsaf.Permissions
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import com.chiller3.rsaf.extension.formattedString
import com.chiller3.rsaf.common.CommonDialog
import com.chiller3.rsaf.files.PhoneAccessDialog
import com.chiller3.rsaf.rclone.RcloneConfig
import com.chiller3.rsaf.rclone.RcloneProvider
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupType
import com.chiller3.rsaf.ui.AppScreen
import com.chiller3.rsaf.ui.BetterSegmentedShapes
import com.chiller3.rsaf.ui.Preference
import com.chiller3.rsaf.ui.PreferenceCategory
import com.chiller3.rsaf.ui.PreferenceColumn
import com.chiller3.rsaf.ui.SwitchPreference
import com.chiller3.rsaf.ui.betterSegmentedShapes
import com.chiller3.rsaf.ui.theme.AppTheme
import kotlinx.coroutines.launch

@Composable
fun SettingsScreen(
    onBack: () -> Unit,
    onLockNow: () -> Unit,
    viewModel: SettingsViewModel = viewModel(),
) {
    val context = LocalContext.current
    val resources = LocalResources.current

    val prefs = remember { Preferences(context) }
    var reloadPrefs by remember { mutableIntStateOf(0) }
    val addFileExtension = remember(reloadPrefs) { prefs.addFileExtension }
    val pretendLocal = remember(reloadPrefs) { prefs.pretendLocal }
    val requireAuth = remember(reloadPrefs) { prefs.requireAuth }
    val inactivityTimeout = remember(reloadPrefs) { prefs.inactivityTimeout }
    val isDebugMode = remember(reloadPrefs) { prefs.isDebugMode }
    val classicFiles = remember(reloadPrefs) { prefs.classicFiles }

    var reloadPerms by remember { mutableIntStateOf(0) }
    val inhibitBatteryOpt = remember(reloadPerms) { Permissions.isInhibitingBatteryOpt(context) }
    val notificationsGranted = remember(reloadPerms) {
        Permissions.have(context, Permissions.NOTIFICATION)
    }
    val localNetworkGranted = remember(reloadPerms) {
        Permissions.have(context, Permissions.LOCAL_NETWORK)
    }

    val remotes by viewModel.remotes.collectAsStateWithLifecycle()
    val hasCommon by viewModel.hasCommon.collectAsStateWithLifecycle()
    val importExportState by viewModel.importExportState.collectAsStateWithLifecycle()

    val requestInteractiveConfiguration = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        val remote = it.data?.getStringExtra(InteractiveConfigurationActivity.EXTRA_REMOTE)
        if (remote == null) {
            viewModel.remoteEdited()
            return@rememberLauncherForActivityResult
        }
        val cancelled = it.resultCode != Activity.RESULT_OK

        viewModel.interactiveConfigurationCompleted(remote, cancelled)
    }
    val requestEditRemote = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        viewModel.remoteEdited()
    }
    val requestSetup = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        viewModel.remoteEdited()
    }
    val requestPermissionActivity = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        reloadPerms++
    }
    val requestPermissionsRequired = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions(),
    ) { granted ->
        if (granted.all { it.value }) {
            reloadPerms++
        } else {
            requestPermissionActivity.launch(Permissions.getAppInfoIntent(context))
        }
    }
    val requestSafImportConfiguration = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocument(),
    ) { uri ->
        uri?.let {
            viewModel.startImportExport(ImportExportMode.IMPORT, it)
        }
    }
    val requestSafExportConfiguration = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument(RcloneConfig.MIMETYPE),
    ) { uri ->
        uri?.let {
            viewModel.startImportExport(ImportExportMode.EXPORT, it)
        }
    }
    val requestSafSaveLogs = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument(Logcat.MIMETYPE),
    ) { uri ->
        uri?.let {
            viewModel.saveLogs(it)
        }
    }

    var showErrorDialog by rememberSaveable { mutableStateOf<String?>(null) }

    AppScreen(
        title = { Text(text = stringResource(R.string.files_action_settings)) },
        onBack = onBack,
    ) { params ->
        LaunchedEffect(Unit) {
            viewModel.alerts.collect { alerts ->
                val alert = alerts.firstOrNull() ?: return@collect
                val msg = when (alert) {
                    is SettingsAlert.ListRemotesFailed ->
                        resources.getString(R.string.alert_list_remotes_failure)
                    is SettingsAlert.RemoteAddSucceeded ->
                        resources.getString(R.string.alert_add_remote_success, alert.remote)
                    is SettingsAlert.RemoteAddPartiallySucceeded ->
                        resources.getString(R.string.alert_add_remote_partial, alert.remote)
                    SettingsAlert.ImportSucceeded ->
                        resources.getString(R.string.alert_import_success)
                    SettingsAlert.ExportSucceeded ->
                        resources.getString(R.string.alert_export_success)
                    is SettingsAlert.ImportFailed ->
                        resources.getString(R.string.alert_import_failure)
                    is SettingsAlert.ExportFailed ->
                        resources.getString(R.string.alert_export_failure)
                    SettingsAlert.ImportCancelled ->
                        resources.getString(R.string.alert_import_cancelled)
                    SettingsAlert.ExportCancelled ->
                        resources.getString(R.string.alert_export_cancelled)
                    is SettingsAlert.LogcatSucceeded ->
                        resources.getString(R.string.alert_logcat_success, alert.uri.formattedString)
                    is SettingsAlert.LogcatFailed ->
                        resources.getString(R.string.alert_logcat_failure, alert.uri.formattedString)
                    SettingsAlert.BrowserNotFound ->
                        resources.getString(R.string.alert_browser_not_found)
                }
                val details = when (alert) {
                    is SettingsAlert.ListRemotesFailed -> alert.error
                    is SettingsAlert.RemoteAddSucceeded -> null
                    is SettingsAlert.RemoteAddPartiallySucceeded -> null
                    SettingsAlert.ImportSucceeded -> null
                    SettingsAlert.ExportSucceeded -> null
                    is SettingsAlert.ImportFailed -> alert.error
                    is SettingsAlert.ExportFailed -> alert.error
                    SettingsAlert.ImportCancelled -> null
                    SettingsAlert.ExportCancelled -> null
                    is SettingsAlert.LogcatSucceeded -> null
                    is SettingsAlert.LogcatFailed -> alert.error
                    SettingsAlert.BrowserNotFound -> null
                }

                val result = params.snackbarHostState.showSnackbar(
                    message = msg,
                    details?.let { resources.getString(R.string.action_details) },
                    withDismissAction = true,
                )
                viewModel.acknowledgeFirstAlert()

                when (result) {
                    SnackbarResult.Dismissed -> {}
                    SnackbarResult.ActionPerformed -> { showErrorDialog = details }
                }
            }
        }

        showErrorDialog?.let { message ->
            ErrorDetailsDialog(
                message = message,
                onDismiss = { showErrorDialog = null },
            )
        }

        SettingsContent(
            importExportState = importExportState,
            inhibitBatteryOpt = inhibitBatteryOpt,
            notificationsGranted = notificationsGranted,
            localNetworkGranted = localNetworkGranted,
            remotes = remotes,
            hasCommon = hasCommon,
            onCommonRemoved = viewModel::remoteEdited,
            addFileExtension = addFileExtension,
            pretendLocal = pretendLocal,
            requireAuth = requireAuth,
            inactivityTimeout = inactivityTimeout,
            isDebugMode = isDebugMode,
            classicFiles = classicFiles,
            rcloneVersion = Rcbridge.rbVersion(),
            onInhibitBatteryOptGrant = {
                requestPermissionActivity.launch(Permissions.getInhibitBatteryOptIntent(context))
            },
            onNotificationsGrant = {
                requestPermissionsRequired.launch(Permissions.NOTIFICATION)
            },
            onLocalNetworkGrant = {
                requestPermissionsRequired.launch(Permissions.LOCAL_NETWORK)
            },
            onSetup = { type ->
                requestSetup.launch(SetupActivity.createIntent(context, type))
            },
            onRemoteAdd = { name ->
                requestInteractiveConfiguration.launch(
                    InteractiveConfigurationActivity.createIntent(context, name, true),
                )
            },
            onRemoteEdit = { name ->
                requestEditRemote.launch(EditRemoteActivity.createIntent(context, name))
            },
            onConfigurationImport = {
                // We intentionally do not filter for specific MIME types because document providers
                // are inconsistent in what MIME types they report for .conf files.
                requestSafImportConfiguration.launch(arrayOf("*/*"))
            },
            onConfigurationExport = {
                requestSafExportConfiguration.launch(RcloneConfig.FILENAME)
            },
            onAddFileExtensionChange = { enabled ->
                prefs.addFileExtension = enabled
                reloadPrefs++
            },
            onPretendLocalChange = { enabled ->
                prefs.pretendLocal = enabled
                reloadPrefs++
            },
            onRequireAuthChange = { enabled ->
                prefs.requireAuth = enabled
                reloadPrefs++
            },
            onInactivityTimeoutChange = { timeout ->
                prefs.inactivityTimeout = timeout
                reloadPrefs++
            },
            onLockNow = onLockNow,
            onClassicFilesChange = { enabled ->
                prefs.classicFiles = enabled
                reloadPrefs++
            },
            onDebugModeChange = { enabled ->
                prefs.isDebugMode = enabled
                reloadPrefs++
            },
            onSourceRepoOpen = {
                val uri = BuildConfig.PROJECT_URL_AT_COMMIT.toUri()
                try {
                    context.startActivity(Intent(Intent.ACTION_VIEW, uri))
                } catch (_: ActivityNotFoundException) {
                    viewModel.addAlert(SettingsAlert.BrowserNotFound)
                }
            },
            onUpstreamRepoOpen = {
                try {
                    context.startActivity(
                        Intent(Intent.ACTION_VIEW, BuildConfig.UPSTREAM_URL.toUri()),
                    )
                } catch (_: ActivityNotFoundException) {
                    viewModel.addAlert(SettingsAlert.BrowserNotFound)
                }
            },
            onSaveLogs = {
                requestSafSaveLogs.launch(Logcat.FILENAME_DEFAULT)
            },
            onAddInternalCacheRemote = {
                viewModel.addInternalCacheRemote()
            },
            isVfsCacheDirty = viewModel::isAnyVfsCacheDirty,
            contentPadding = params.contentPadding,
        )
    }

    if (importExportState?.status == ImportExportState.Status.NEED_PASSWORD) {
        PasswordDialog(
            mode = importExportState!!.mode,
            onSelect = { password ->
                viewModel.setImportExportPassword(RcloneConfig.Password(password))
            },
            onDismiss = {
                viewModel.cancelPendingImportExport()
            },
        )
    }

    LaunchedEffect(Unit) {
        viewModel.activityActions.collect {
            if (it.refreshRoots) {
                RcloneProvider.notifyRootsChanged(context)
            }
            viewModel.activityActionCompleted()
        }
    }
}

@Composable
private fun SettingsContent(
    importExportState: ImportExportState?,
    inhibitBatteryOpt: Boolean,
    notificationsGranted: Boolean,
    localNetworkGranted: Boolean,
    remotes: List<Remote>,
    hasCommon: Boolean,
    onCommonRemoved: () -> Unit,
    addFileExtension: Boolean,
    pretendLocal: Boolean,
    requireAuth: Boolean,
    inactivityTimeout: Int,
    isDebugMode: Boolean,
    classicFiles: Boolean,
    rcloneVersion: String,
    onInhibitBatteryOptGrant: () -> Unit,
    onNotificationsGrant: () -> Unit,
    onLocalNetworkGrant: () -> Unit,
    onSetup: (SetupType) -> Unit,
    onRemoteAdd: (String) -> Unit,
    onRemoteEdit: (String) -> Unit,
    onConfigurationImport: () -> Unit,
    onConfigurationExport: () -> Unit,
    onAddFileExtensionChange: (Boolean) -> Unit,
    onPretendLocalChange: (Boolean) -> Unit,
    onRequireAuthChange: (Boolean) -> Unit,
    onInactivityTimeoutChange: (Int) -> Unit,
    onLockNow: () -> Unit,
    onClassicFilesChange: (Boolean) -> Unit,
    onDebugModeChange: (Boolean) -> Unit,
    onSourceRepoOpen: () -> Unit,
    onUpstreamRepoOpen: () -> Unit,
    onSaveLogs: () -> Unit,
    onAddInternalCacheRemote: () -> Unit,
    isVfsCacheDirty: suspend () -> Boolean,
    contentPadding: PaddingValues = PaddingValues(),
) {
    data class MissingPermission(
        val key: String,
        val title: String,
        val summary: String,
        val onGrant: () -> Unit,
    )

    val missingPermissions = mutableListOf<MissingPermission>().apply {
        if (!inhibitBatteryOpt) {
            add(MissingPermission(
                key = "inhibit_battery_opt",
                title = stringResource(R.string.pref_inhibit_battery_opt_name),
                summary = stringResource(R.string.pref_inhibit_battery_opt_desc),
                onGrant = onInhibitBatteryOptGrant,
            ))
        }
        if (!notificationsGranted) {
            add(MissingPermission(
                key = "allow_notifications",
                title = stringResource(R.string.pref_allow_notifications_name),
                summary = stringResource(R.string.pref_allow_notifications_desc),
                onGrant = onNotificationsGrant,
            ))
        }
    }

    val scope = rememberCoroutineScope()
    var showVfsWarningDialog by rememberSaveable { mutableStateOf<VfsCacheDeletionReason?>(null) }
    var showRemoteNameDialog by rememberSaveable { mutableStateOf<RemoteNameDialogAction?>(null) }
    var showInactivityTimeoutDialog by rememberSaveable { mutableStateOf(false) }
    var showPhoneAccessDialog by rememberSaveable { mutableStateOf(false) }
    var showCommonDialog by rememberSaveable { mutableStateOf(false) }

    PreferenceColumn(contentPadding = contentPadding) {
        if (missingPermissions.isNotEmpty()) {
            item(key = "permissions") {
                PreferenceCategory(
                    title = { Text(text = stringResource(R.string.pref_header_permissions)) },
                    modifier = Modifier.animateItem(),
                )
            }

            itemsIndexed(missingPermissions, key = { _, m -> m.key }) { index, missing ->
                Preference(
                    onClick = missing.onGrant,
                    shapes = betterSegmentedShapes(index, missingPermissions.size),
                    title = { Text(text = missing.title) },
                    summary = { Text(text = missing.summary) },
                    modifier = Modifier.animateItem(),
                )
            }
        }

        val setupItems = listOf(
            SetupType.GOOGLE_DRIVE to
                    (R.string.setup_google_name to R.string.setup_google_desc),
            SetupType.KDRIVE to
                    (R.string.setup_kdrive_name to R.string.setup_kdrive_desc),
            SetupType.FILEN to
                    (R.string.setup_filen_name to R.string.setup_filen_desc),
            SetupType.VAULT to
                    (R.string.setup_vault_name to R.string.setup_vault_desc),
        )

        // The shared interface has its own settings for these.
        if (classicFiles) item(key = "setup") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_setup)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) itemsIndexed(
            setupItems,
            key = { _, item -> "setup_${item.first}" },
        ) { index, item ->
            Preference(
                onClick = { onSetup(item.first) },
                enabled = importExportState == null,
                shapes = betterSegmentedShapes(index, setupItems.size),
                title = { Text(text = stringResource(item.second.first)) },
                summary = { Text(text = stringResource(item.second.second)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (remotes.isNotEmpty()) {
            item(key = "remotes") {
                PreferenceCategory(
                    title = { Text(text = stringResource(R.string.pref_header_remotes)) },
                    modifier = Modifier.animateItem(),
                )
            }
        }

        itemsIndexed(remotes, key = { _, remote -> "remote_${remote.name}" }) { index, remote ->
            Preference(
                onClick = { onRemoteEdit(remote.name) },
                enabled = importExportState == null,
                shapes = betterSegmentedShapes(index, remotes.size),
                title = { Text(text = remote.name) },
                summary = {
                    Text(
                        text = providerDescription(remote.provider),
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "common_header") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.common_title)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "common") {
            Preference(
                onClick = {
                    if (hasCommon) {
                        showCommonDialog = true
                    } else {
                        onSetup(SetupType.COMMON)
                    }
                },
                enabled = importExportState == null,
                shapes = BetterSegmentedShapes.single(),
                title = {
                    Text(
                        text = stringResource(if (hasCommon) {
                            R.string.common_pref_manage
                        } else {
                            R.string.common_pref_create
                        }),
                    )
                },
                summary = { Text(text = stringResource(R.string.common_pref_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "phone_access_header") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.files_header_phone)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "phone_access") {
            Preference(
                onClick = { showPhoneAccessDialog = true },
                shapes = BetterSegmentedShapes.single(),
                title = { Text(text = stringResource(R.string.files_access_title)) },
                summary = { Text(text = stringResource(R.string.files_access_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "configuration") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_configuration)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "import_configuration") {
            Preference(
                onClick = {
                    scope.launch {
                        if (isVfsCacheDirty()) {
                            showVfsWarningDialog = VfsCacheDeletionReason.Import
                        } else {
                            onConfigurationImport()
                        }
                    }
                },
                enabled = importExportState == null,
                shapes = BetterSegmentedShapes.top(),
                title = { Text(text = stringResource(R.string.pref_import_configuration_name)) },
                summary = { Text(text = stringResource(R.string.pref_import_configuration_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (classicFiles) item(key = "export_configuration") {
            Preference(
                onClick = onConfigurationExport,
                enabled = importExportState == null,
                shapes = BetterSegmentedShapes.bottom(),
                title = { Text(text = stringResource(R.string.pref_export_configuration_name)) },
                summary = { Text(text = stringResource(R.string.pref_export_configuration_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "behavior") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_behavior)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "classic_files") {
            SwitchPreference(
                checked = classicFiles,
                onCheckedChange = onClassicFilesChange,
                shapes = BetterSegmentedShapes.top(),
                title = { Text(text = stringResource(R.string.pref_classic_files_name)) },
                summary = { Text(text = stringResource(R.string.pref_classic_files_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "add_file_extension") {
            SwitchPreference(
                checked = addFileExtension,
                onCheckedChange = onAddFileExtensionChange,
                shapes = BetterSegmentedShapes.middle(),
                title = { Text(text = stringResource(R.string.pref_add_file_extension_name)) },
                summary = { Text(text = stringResource(R.string.pref_add_file_extension_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "pretend_local") {
            SwitchPreference(
                checked = pretendLocal,
                onCheckedChange = onPretendLocalChange,
                shapes = BetterSegmentedShapes.bottom(),
                title = { Text(text = stringResource(R.string.pref_pretend_local_name)) },
                summary = { Text(text = stringResource(R.string.pref_pretend_local_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "app_lock") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_app_lock)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "require_auth") {
            SwitchPreference(
                checked = requireAuth,
                onCheckedChange = onRequireAuthChange,
                shapes = BetterSegmentedShapes.top(),
                title = { Text(text = stringResource(R.string.pref_require_auth_name)) },
                summary = { Text(text = stringResource(R.string.pref_require_auth_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "inactivity_timeout") {
            Preference(
                onClick = { showInactivityTimeoutDialog = true },
                enabled = requireAuth,
                shapes = BetterSegmentedShapes.middle(),
                title = { Text(text = stringResource(R.string.pref_inactivity_timeout_name)) },
                summary = { Text(text = inactivityTimeoutSummary(inactivityTimeout)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "lock_now") {
            Preference(
                onClick = onLockNow,
                enabled = requireAuth,
                shapes = BetterSegmentedShapes.bottom(),
                title = { Text(text = stringResource(R.string.pref_lock_now_name)) },
                summary = { Text(text = stringResource(R.string.pref_lock_now_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "advanced") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_advanced)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "add_remote") {
            Preference(
                onClick = { showRemoteNameDialog = RemoteNameDialogAction.Add },
                enabled = importExportState == null,
                shapes = if (localNetworkGranted) {
                    BetterSegmentedShapes.single()
                } else {
                    BetterSegmentedShapes.top()
                },
                title = { Text(text = stringResource(R.string.pref_add_remote_name)) },
                summary = { Text(text = stringResource(R.string.pref_add_remote_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (!localNetworkGranted) {
            item(key = "allow_local_network") {
                Preference(
                    onClick = onLocalNetworkGrant,
                    shapes = BetterSegmentedShapes.bottom(),
                    title = { Text(text = stringResource(R.string.pref_allow_local_network_name)) },
                    summary = { Text(text = stringResource(R.string.pref_allow_local_network_desc)) },
                    modifier = Modifier.animateItem(),
                )
            }
        }

        item(key = "about") {
            PreferenceCategory(
                title = { Text(text = stringResource(R.string.pref_header_about)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "version") {
            Preference(
                onClick = onSourceRepoOpen,
                onLongClick = { onDebugModeChange(!isDebugMode) },
                shapes = BetterSegmentedShapes.top(),
                title = { Text(text = stringResource(R.string.pref_version_name)) },
                summary = { Text(text = versionSummary(isDebugMode, rcloneVersion)) },
                modifier = Modifier.animateItem(),
            )
        }

        item(key = "based_on") {
            Preference(
                onClick = onUpstreamRepoOpen,
                shapes = BetterSegmentedShapes.bottom(),
                title = { Text(text = stringResource(R.string.pref_based_on_name)) },
                summary = { Text(text = stringResource(R.string.pref_based_on_desc)) },
                modifier = Modifier.animateItem(),
            )
        }

        if (isDebugMode) {
            item(key = "debug") {
                PreferenceCategory(
                    title = { Text(text = stringResource(R.string.pref_header_debug)) },
                    modifier = Modifier.animateItem(),
                )
            }

            item(key = "save_logs") {
                Preference(
                    onClick = onSaveLogs,
                    shapes = BetterSegmentedShapes.top(),
                    title = { Text(text = stringResource(R.string.pref_save_logs_name)) },
                    summary = { Text(text = stringResource(R.string.pref_save_logs_desc)) },
                    modifier = Modifier.animateItem(),
                )
            }

            item(key = "add_internal_cache_remote") {
                Preference(
                    onClick = onAddInternalCacheRemote,
                    shapes = BetterSegmentedShapes.bottom(),
                    title = { Text(text = stringResource(R.string.pref_add_internal_cache_remote_name)) },
                    summary = { Text(text = stringResource(R.string.pref_add_internal_cache_remote_desc)) },
                    modifier = Modifier.animateItem(),
                )
            }
        }
    }

    showVfsWarningDialog?.let { reason ->
        VfsCacheDeletionDialog(
            reason = reason,
            onConfirm = {
                when (reason) {
                    VfsCacheDeletionReason.Import -> onConfigurationImport()
                    else -> throw IllegalStateException("Invalid reason: $reason")
                }

                showVfsWarningDialog = null
            },
            onDismiss = {
                showVfsWarningDialog = null
            }
        )
    }

    showRemoteNameDialog?.let { action ->
        RemoteNameDialog(
            action = action,
            existingRemotes = remotes.map { it.name },
            onSelect = { name ->
                onRemoteAdd(name)
                showRemoteNameDialog = null
            },
            onDismiss = {
                showRemoteNameDialog = null
            },
        )
    }

    if (showPhoneAccessDialog) {
        PhoneAccessDialog(onChanged = {}, onDismiss = { showPhoneAccessDialog = false })
    }

    if (showCommonDialog) {
        CommonDialog(
            onRemoved = onCommonRemoved,
            onDismiss = { showCommonDialog = false },
        )
    }

    if (showInactivityTimeoutDialog) {
        InactivityTimeoutDialog(
            initialTimeout = inactivityTimeout,
            onSelect = { timeout ->
                onInactivityTimeoutChange(timeout)
                showInactivityTimeoutDialog = false
            },
            onDismiss = {
                showInactivityTimeoutDialog = false
            },
        )
    }
}

@Composable
private fun providerDescription(provider: RcloneRpc.Provider) = when (provider.name) {
    SetupType.GOOGLE_DRIVE.rcloneType -> stringResource(R.string.setup_google_name)
    SetupType.KDRIVE.rcloneType -> stringResource(R.string.setup_kdrive_name)
    SetupType.FILEN.rcloneType -> stringResource(R.string.setup_filen_name)
    SetupType.VAULT.rcloneType -> stringResource(R.string.setup_vault_type)
    else -> provider.description
}

@Composable
private fun inactivityTimeoutSummary(timeout: Int) =
    pluralStringResource(R.plurals.pref_inactivity_timeout_desc, timeout, timeout)

@Composable
private fun versionSummary(isDebugMode: Boolean, rcloneVersion: String) = buildString {
    append(BuildConfig.VERSION_NAME)

    append(" (")
    append(BuildConfig.BUILD_TYPE)
    if (isDebugMode) {
        append("+debugmode")
    }
    append(")\nrclone ")

    append(rcloneVersion)
}

@Preview(
    name = "Light Mode",
    showBackground = true,
)
@Preview(
    name = "Dark Mode",
    uiMode = Configuration.UI_MODE_NIGHT_YES,
    showBackground = true,
)
@Composable
private fun PreviewSettingsScreen() {
    AppTheme {
        AppScreen(
            title = { Text(text = stringResource(R.string.app_name)) },
        ) { params ->
            SettingsContent(
                importExportState = null,
                inhibitBatteryOpt = false,
                notificationsGranted = false,
                localNetworkGranted = false,
                remotes = emptyList(),
                hasCommon = true,
                onCommonRemoved = {},
                addFileExtension = true,
                pretendLocal = false,
                requireAuth = true,
                inactivityTimeout = 60,
                isDebugMode = true,
                classicFiles = true,
                rcloneVersion = "1.74.2-rsaf.0",
                onInhibitBatteryOptGrant = {},
                onNotificationsGrant = {},
                onLocalNetworkGrant = {},
                onSetup = {},
                onRemoteAdd = {},
                onRemoteEdit = {},
                onConfigurationImport = {},
                onConfigurationExport = {},
                onAddFileExtensionChange = {},
                onPretendLocalChange = {},
                onRequireAuthChange = {},
                onInactivityTimeoutChange = {},
                onLockNow = {},
                onClassicFilesChange = {},
                onDebugModeChange = {},
                onSourceRepoOpen = {},
                onUpstreamRepoOpen = {},
                onSaveLogs = {},
                onAddInternalCacheRemote = {},
                isVfsCacheDirty = { false },
                contentPadding = params.contentPadding,
            )
        }
    }
}
