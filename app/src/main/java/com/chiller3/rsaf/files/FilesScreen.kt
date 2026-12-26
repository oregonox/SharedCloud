/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.text.format.DateUtils
import android.text.format.Formatter
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.plus
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedListItem
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.chiller3.rsaf.R
import com.chiller3.rsaf.setup.SetupType
import com.chiller3.rsaf.ui.AppScreen
import com.chiller3.rsaf.ui.Preference
import com.chiller3.rsaf.ui.PreferenceCategory
import com.chiller3.rsaf.ui.PreferenceColumn
import com.chiller3.rsaf.ui.PreferenceDefaults
import com.chiller3.rsaf.ui.betterSegmentedShapes
import com.chiller3.rsaf.ui.theme.Icons

private sealed interface FilesDialog {
    data object PhoneAccess : FilesDialog

    data object CreateDir : FilesDialog

    data class Rename(val item: FileItem) : FilesDialog

    data object Delete : FilesDialog

    data class RemoveFolder(val folder: FileItem) : FilesDialog
}

@Composable
fun FilesScreen(
    viewModel: FilesViewModel,
    onSettings: () -> Unit,
    onSetup: (SetupType) -> Unit,
) {
    val context = LocalContext.current

    val home by viewModel.home.collectAsStateWithLifecycle()
    val path by viewModel.path.collectAsStateWithLifecycle()
    val listing by viewModel.listing.collectAsStateWithLifecycle()
    val selection by viewModel.selection.collectAsStateWithLifecycle()
    val clipboard by viewModel.clipboard.collectAsStateWithLifecycle()
    val pendingPaste by viewModel.pendingPaste.collectAsStateWithLifecycle()
    val viewing by viewModel.viewing.collectAsStateWithLifecycle()
    val busy by viewModel.busy.collectAsStateWithLifecycle()
    val failures by viewModel.failures.collectAsStateWithLifecycle()
    val sort by viewModel.sort.collectAsStateWithLifecycle()
    val showHidden by viewModel.showHidden.collectAsStateWithLifecycle()
    val transfer by TransferService.state.collectAsStateWithLifecycle()

    var dialog by remember { mutableStateOf<FilesDialog?>(null) }
    val stateHolder = rememberSaveableStateHolder()

    // The accounts and the access to the device can change in other activities.
    LifecycleResumeEffect(Unit) {
        viewModel.refreshHome()
        onPauseOrDispose {}
    }

    BackHandler(enabled = path.isNotEmpty() || selection.isNotEmpty() || viewing != null) {
        viewModel.goBack()
    }

    viewing?.let { item ->
        FileViewer(
            item = item,
            images = listing.items.filter { it.isImage },
            onShow = viewModel::view,
            onOpenWith = { viewModel.openExternally(it, true) },
            onBack = { viewModel.goBack() },
        )
        FilesEvents(viewModel, null)
        return
    }

    val requestImport = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenMultipleDocuments(),
    ) { uris ->
        viewModel.import(uris)
    }
    val requestDownloadFolder = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { uri ->
        if (uri != null) {
            PhoneAccess.addFolder(context, uri)
            viewModel.download(FileItem(DocumentStore.rootUri(uri), "", true))
        }
    }

    val dir = path.lastOrNull()
    val isCloud = dir != null && FileStore.of(context, dir.uri) is CloudStore

    AppScreen(
        title = {
            Text(
                text = when {
                    selection.isNotEmpty() -> pluralStringResource(
                        R.plurals.files_selected, selection.size, selection.size)
                    dir != null -> dir.name
                    else -> stringResource(R.string.app_name)
                },
                maxLines = 1,
                overflow = TextOverflow.MiddleEllipsis,
            )
        },
        onBack = if (dir != null) {
            { viewModel.goBack() }
        } else {
            null
        },
        backIsExit = selection.isNotEmpty(),
        actions = {
            if (selection.isNotEmpty()) {
                SelectionActions(
                    selection = selection,
                    enabled = !busy,
                    canDownload = isCloud,
                    onCopy = { viewModel.copySelection(false) },
                    onMove = { viewModel.copySelection(true) },
                    onDelete = { dialog = FilesDialog.Delete },
                    onRename = { dialog = FilesDialog.Rename(it) },
                    onDownload = {
                        if (home.hasAllAccess) {
                            viewModel.download(null)
                        } else {
                            requestDownloadFolder.launch(null)
                        }
                    },
                    onShare = viewModel::shareSelection,
                    onOpenWith = {
                        viewModel.clearSelection()
                        viewModel.openExternally(it, true)
                    },
                    onSelectAll = viewModel::selectAll,
                )
            } else if (dir != null) {
                FolderActions(
                    sort = sort,
                    showHidden = showHidden,
                    onSort = viewModel::setSort,
                    onShowHidden = viewModel::setShowHidden,
                    onRefresh = viewModel::refresh,
                )
            } else {
                IconButton(onClick = onSettings) {
                    Icon(
                        imageVector = FileIcons.Settings,
                        contentDescription = stringResource(R.string.files_action_settings),
                    )
                }
            }
        },
        bottomBar = {
            BottomBars(
                transfer = transfer,
                clipboard = clipboard,
                canPaste = dir != null && !busy,
                onPaste = viewModel::paste,
                onClearClipboard = viewModel::clearClipboard,
            )
        },
        floatingActionButton = {
            if (dir != null && selection.isEmpty() && clipboard == null) {
                AddButton(
                    enabled = !busy,
                    onCreateDir = { dialog = FilesDialog.CreateDir },
                    onImport = { requestImport.launch(arrayOf("*/*")) },
                )
            }
        },
    ) { params ->
        FilesEvents(viewModel) { params.snackbarHostState.showSnackbar(it) }

        // Remember the scroll position of every opened folder.
        stateHolder.SaveableStateProvider(path.joinToString("\n") { it.uri.toString() }) {
            if (dir == null) {
                HomeContent(
                    home = home,
                    onOpen = viewModel::open,
                    onPhoneAccess = { dialog = FilesDialog.PhoneAccess },
                    onRemoveFolder = { dialog = FilesDialog.RemoveFolder(it) },
                    onSetup = onSetup,
                    contentPadding = params.contentPadding,
                )
            } else {
                FolderContent(
                    listing = listing,
                    selection = selection,
                    onOpen = {
                        if (selection.isEmpty()) {
                            viewModel.open(it)
                        } else {
                            viewModel.toggleSelection(it)
                        }
                    },
                    onSelect = viewModel::toggleSelection,
                    onRetry = viewModel::refresh,
                    contentPadding = params.contentPadding,
                )
            }
        }
    }

    when (val d = dialog) {
        null -> {}
        FilesDialog.PhoneAccess -> PhoneAccessDialog(
            onChanged = viewModel::refreshHome,
            onDismiss = { dialog = null },
        )
        FilesDialog.CreateDir -> NameDialog(
            title = stringResource(R.string.files_action_create_dir),
            initialName = "",
            check = { viewModel.checkName(it, null) },
            onSelect = {
                dialog = null
                viewModel.createDir(it)
            },
            onDismiss = { dialog = null },
        )
        is FilesDialog.Rename -> NameDialog(
            title = stringResource(R.string.files_action_rename),
            initialName = d.item.name,
            check = { viewModel.checkName(it, d.item) },
            onSelect = {
                dialog = null
                viewModel.rename(d.item, it)
            },
            onDismiss = { dialog = null },
        )
        FilesDialog.Delete -> ConfirmDialog(
            title = pluralStringResource(
                R.plurals.files_delete_title, selection.size, selection.size),
            message = stringResource(if (isCloud) {
                R.string.files_delete_cloud_desc
            } else {
                R.string.files_delete_phone_desc
            }),
            confirm = stringResource(R.string.files_action_delete),
            onConfirm = {
                dialog = null
                viewModel.deleteSelection()
            },
            onDismiss = { dialog = null },
        )
        is FilesDialog.RemoveFolder -> ConfirmDialog(
            title = stringResource(R.string.files_remove_folder_title, d.folder.name),
            message = stringResource(R.string.files_remove_folder_desc),
            confirm = stringResource(R.string.files_action_remove),
            onConfirm = {
                dialog = null
                viewModel.removeFolder(d.folder)
            },
            onDismiss = { dialog = null },
        )
    }

    pendingPaste?.let {
        ConflictDialog(it, viewModel::resolveConflict)
    }

    if (failures.isNotEmpty()) {
        FailuresDialog(failures, viewModel::acknowledgeFailures)
    }
}

/** Handles what can only be done with a context. */
@Composable
private fun FilesEvents(viewModel: FilesViewModel, showMessage: (suspend (String) -> Unit)?) {
    val context = LocalContext.current

    LaunchedEffect(Unit) {
        viewModel.events.collect { events ->
            val event = events.firstOrNull() ?: return@collect
            val message = when (event) {
                is FilesEvent.Message -> event.text
                is FilesEvent.Open -> openFile(context, event)
                is FilesEvent.Share -> {
                    shareFiles(context, event)
                    null
                }
            }

            if (message == null) {
                // Nothing to show.
            } else if (showMessage != null) {
                showMessage(message)
            } else {
                Toast.makeText(context, message, Toast.LENGTH_LONG).show()
            }
            viewModel.acknowledgeEvent()
        }
    }
}

/** Returns an error message on failure. */
private fun openFile(context: Context, event: FilesEvent.Open): String? {
    val intent = Intent(Intent.ACTION_VIEW)
        .setDataAndType(event.uri, event.mimeType)
        .addFlags(
            Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)

    return try {
        context.startActivity(if (event.choose) {
            Intent.createChooser(intent, null)
        } else {
            intent
        })
        null
    } catch (_: ActivityNotFoundException) {
        context.getString(R.string.files_error_no_app)
    } catch (_: SecurityException) {
        context.getString(R.string.files_error_no_app)
    }
}

private fun shareFiles(context: Context, event: FilesEvent.Share) {
    val intent = if (event.uris.size == 1) {
        Intent(Intent.ACTION_SEND).putExtra(Intent.EXTRA_STREAM, event.uris.first())
    } else {
        Intent(Intent.ACTION_SEND_MULTIPLE)
            .putParcelableArrayListExtra(Intent.EXTRA_STREAM, ArrayList(event.uris))
    }

    intent.type = event.mimeType
    intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    // The permissions are only granted for what is in here.
    intent.clipData = ClipData.newRawUri(null, event.uris.first()).apply {
        event.uris.drop(1).forEach { addItem(ClipData.Item(it)) }
    }

    context.startActivity(Intent.createChooser(intent, null))
}

@Composable
private fun MenuButton(
    icon: ImageVector,
    description: String,
    content: @Composable (dismiss: () -> Unit) -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }

    Box {
        IconButton(onClick = { expanded = true }) {
            Icon(imageVector = icon, contentDescription = description)
        }
        DropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
            content { expanded = false }
        }
    }
}

@Composable
private fun MenuItem(text: String, checked: Boolean = false, onClick: () -> Unit) {
    DropdownMenuItem(
        text = { Text(text = text) },
        onClick = onClick,
        trailingIcon = if (checked) {
            { Icon(imageVector = Icons.Check, contentDescription = null) }
        } else {
            null
        },
    )
}

@Composable
private fun SelectionActions(
    selection: Set<FileItem>,
    enabled: Boolean,
    canDownload: Boolean,
    onCopy: () -> Unit,
    onMove: () -> Unit,
    onDelete: () -> Unit,
    onRename: (FileItem) -> Unit,
    onDownload: () -> Unit,
    onShare: () -> Unit,
    onOpenWith: (FileItem) -> Unit,
    onSelectAll: () -> Unit,
) {
    for ([icon, label, onClick] in listOf(
        Triple(FileIcons.Copy, R.string.files_action_copy, onCopy),
        Triple(FileIcons.Cut, R.string.files_action_move, onMove),
        Triple(FileIcons.Delete, R.string.files_action_delete, onDelete),
    )) {
        IconButton(onClick = onClick, enabled = enabled) {
            Icon(imageVector = icon, contentDescription = stringResource(label))
        }
    }

    MenuButton(FileIcons.More, stringResource(R.string.files_action_more)) { dismiss ->
        val single = selection.singleOrNull()

        if (single != null) {
            MenuItem(stringResource(R.string.files_action_rename)) {
                dismiss()
                onRename(single)
            }
        }
        if (canDownload) {
            MenuItem(stringResource(R.string.files_action_download)) {
                dismiss()
                onDownload()
            }
        }
        if (single != null && !single.isDir) {
            MenuItem(stringResource(R.string.files_action_open_with)) {
                dismiss()
                onOpenWith(single)
            }
        }
        if (selection.any { !it.isDir }) {
            MenuItem(stringResource(R.string.files_action_share)) {
                dismiss()
                onShare()
            }
        }
        MenuItem(stringResource(R.string.files_action_select_all)) {
            dismiss()
            onSelectAll()
        }
    }
}

@Composable
private fun FolderActions(
    sort: FileSort,
    showHidden: Boolean,
    onSort: (FileSort) -> Unit,
    onShowHidden: (Boolean) -> Unit,
    onRefresh: () -> Unit,
) {
    MenuButton(FileIcons.More, stringResource(R.string.files_action_more)) { dismiss ->
        MenuItem(stringResource(R.string.files_action_refresh)) {
            dismiss()
            onRefresh()
        }
        for ([value, label] in listOf(
            FileSort.NAME to R.string.files_sort_name,
            FileSort.DATE to R.string.files_sort_date,
            FileSort.SIZE to R.string.files_sort_size,
        )) {
            MenuItem(stringResource(label), checked = sort == value) {
                dismiss()
                onSort(value)
            }
        }
        MenuItem(stringResource(R.string.files_show_hidden), checked = showHidden) {
            dismiss()
            onShowHidden(!showHidden)
        }
    }
}

@Composable
private fun AddButton(enabled: Boolean, onCreateDir: () -> Unit, onImport: () -> Unit) {
    var expanded by remember { mutableStateOf(false) }

    Box {
        FloatingActionButton(onClick = { expanded = enabled }) {
            Icon(
                imageVector = FileIcons.Add,
                contentDescription = stringResource(R.string.files_action_add),
            )
        }
        DropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
            MenuItem(stringResource(R.string.files_action_create_dir)) {
                expanded = false
                onCreateDir()
            }
            MenuItem(stringResource(R.string.files_action_import)) {
                expanded = false
                onImport()
            }
        }
    }
}

@Composable
private fun BottomBars(
    transfer: TransferState?,
    clipboard: Clipboard?,
    canPaste: Boolean,
    onPaste: () -> Unit,
    onClearClipboard: () -> Unit,
) {
    if (transfer == null && clipboard == null) {
        return
    }

    Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            transfer?.let { TransferBar(it) }

            clipboard?.let {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        text = if (canPaste) {
                            pluralStringResource(
                                if (it.move) {
                                    R.plurals.files_clipboard_move
                                } else {
                                    R.plurals.files_clipboard_copy
                                },
                                it.items.size,
                                it.items.size,
                            )
                        } else {
                            stringResource(R.string.files_clipboard_choose)
                        },
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onClearClipboard) {
                        Text(text = stringResource(android.R.string.cancel))
                    }
                    Button(onClick = onPaste, enabled = canPaste) {
                        Text(text = stringResource(R.string.files_action_paste))
                    }
                }
            }
        }
    }
}

@Composable
private fun TransferBar(transfer: TransferState) {
    val context = LocalContext.current
    val progress = transfer.progress

    Row(verticalAlignment = Alignment.CenterVertically) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Text(
                text = progress.name.ifEmpty { stringResource(R.string.files_transfer_title) },
                maxLines = 1,
                overflow = TextOverflow.MiddleEllipsis,
            )
            if (progress.totalFiles > 0) {
                LinearProgressIndicator(
                    progress = { progress.permille / 1000f },
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(
                    text = stringResource(
                        R.string.files_transfer_progress,
                        progress.files,
                        progress.totalFiles,
                        Formatter.formatShortFileSize(context, progress.bytes),
                        Formatter.formatShortFileSize(context, progress.totalBytes),
                    ),
                    style = MaterialTheme.typography.bodySmall,
                )
            } else {
                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            }
            if (transfer.queued > 0) {
                Text(
                    text = pluralStringResource(
                        R.plurals.files_transfer_queued, transfer.queued, transfer.queued),
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }
        TextButton(onClick = { TransferService.cancel() }) {
            Text(text = stringResource(android.R.string.cancel))
        }
    }
}

@Composable
private fun HomeContent(
    home: Home,
    onOpen: (FileItem) -> Unit,
    onPhoneAccess: () -> Unit,
    onRemoveFolder: (FileItem) -> Unit,
    onSetup: (SetupType) -> Unit,
    contentPadding: PaddingValues,
) {
    if (!home.loaded) {
        Centered(contentPadding) { CircularProgressIndicator() }
        return
    }

    PreferenceColumn(contentPadding = contentPadding) {
        category("phone", R.string.files_header_phone)

        val places = home.volumes.map { it to false } + home.folders.map { it to true }

        itemsIndexed(places, key = { _, place -> place.first.uri.toString() }) { index, place ->
            val [item, isFolder] = place

            PlaceItem(
                icon = when {
                    isFolder -> FileIcons.Folder
                    index == 0 -> FileIcons.Phone
                    else -> FileIcons.SdCard
                },
                title = item.name,
                summary = if (isFolder) stringResource(R.string.files_folder_desc) else null,
                index = index,
                count = places.size + 1,
                onClick = { onOpen(item) },
                onLongClick = if (isFolder) {
                    { onRemoveFolder(item) }
                } else {
                    null
                },
            )
        }

        item(key = "phone_access") {
            PlaceItem(
                icon = FileIcons.Settings,
                title = stringResource(R.string.files_access_title),
                summary = stringResource(if (home.hasAllAccess) {
                    R.string.files_access_summary_all
                } else if (home.folders.isNotEmpty()) {
                    R.string.files_access_summary_folders
                } else {
                    R.string.files_access_summary_none
                }),
                index = places.size,
                count = places.size + 1,
                onClick = onPhoneAccess,
            )
        }

        category("clouds", R.string.files_header_clouds)

        itemsIndexed(home.clouds, key = { _, cloud -> "cloud_${cloud.item.name}" }) { index, cloud ->
            PlaceItem(
                icon = if (cloud.isVault) FileIcons.Lock else FileIcons.Cloud,
                title = cloud.item.name,
                summary = cloudSummary(cloud),
                index = index,
                count = home.clouds.size,
                onClick = { onOpen(cloud.item) },
            )
        }

        category("connect", R.string.pref_header_setup)

        val setupItems = listOf(
            SetupType.GOOGLE_DRIVE to R.string.setup_google_name,
            SetupType.KDRIVE to R.string.setup_kdrive_name,
            SetupType.FILEN to R.string.setup_filen_name,
            SetupType.VAULT to R.string.setup_vault_name,
        )

        itemsIndexed(setupItems, key = { _, item -> "setup_${item.first}" }) { index, item ->
            Preference(
                onClick = { onSetup(item.first) },
                shapes = betterSegmentedShapes(index, setupItems.size),
                title = { Text(text = stringResource(item.second)) },
            )
        }
    }
}

@Composable
private fun cloudSummary(cloud: CloudPlace): String {
    val context = LocalContext.current
    val type = stringResource(when (cloud.type) {
        SetupType.GOOGLE_DRIVE.rcloneType -> R.string.setup_google_name
        SetupType.KDRIVE.rcloneType -> R.string.setup_kdrive_name
        SetupType.FILEN.rcloneType -> R.string.setup_filen_name
        SetupType.VAULT.rcloneType -> R.string.setup_vault_name
        else -> R.string.files_other_cloud
    })
    val free = cloud.usage?.let { usage ->
        usage.free ?: usage.used?.let { used -> usage.total?.minus(used) }
    }

    return if (free != null) {
        stringResource(
            R.string.files_cloud_free, type, Formatter.formatShortFileSize(context, free))
    } else {
        type
    }
}

private fun LazyListScope.category(key: String, title: Int) = item(key = "category_$key") {
    PreferenceCategory(title = { Text(text = stringResource(title)) })
}

@Composable
private fun PlaceItem(
    icon: ImageVector,
    title: String,
    summary: String?,
    index: Int,
    count: Int,
    onClick: () -> Unit,
    onLongClick: (() -> Unit)? = null,
) {
    SegmentedListItem(
        onClick = onClick,
        shapes = betterSegmentedShapes(index, count),
        leadingContent = { Icon(imageVector = icon, contentDescription = null) },
        supportingContent = summary?.let { { Text(text = it) } },
        onLongClick = onLongClick,
        colors = PreferenceDefaults.preferenceColors(),
        content = { Text(text = title) },
    )
}

@Composable
private fun Centered(contentPadding: PaddingValues, content: @Composable () -> Unit) {
    Box(
        modifier = Modifier.fillMaxSize().padding(contentPadding).padding(24.dp),
        contentAlignment = Alignment.Center,
    ) {
        content()
    }
}

@Composable
private fun FolderContent(
    listing: Listing,
    selection: Set<FileItem>,
    onOpen: (FileItem) -> Unit,
    onSelect: (FileItem) -> Unit,
    onRetry: () -> Unit,
    contentPadding: PaddingValues,
) {
    if (listing.error != null) {
        Centered(contentPadding) {
            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                Text(text = listing.error, textAlign = TextAlign.Center)
                Button(onClick = onRetry, enabled = !listing.loading) {
                    Text(text = stringResource(R.string.files_action_retry))
                }
            }
        }
        return
    } else if (listing.items.isEmpty()) {
        Centered(contentPadding) {
            if (listing.loading) {
                CircularProgressIndicator()
            } else {
                Text(text = stringResource(R.string.files_empty))
            }
        }
        return
    }

    Column(modifier = Modifier.fillMaxSize()) {
        if (listing.loading) {
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
        }

        // The extra space prevents the button from covering the last file.
        PreferenceColumn(contentPadding = contentPadding + PaddingValues(bottom = 88.dp)) {
            itemsIndexed(listing.items, key = { _, item -> item.uri.toString() }) { index, item ->
                FileRow(
                    item = item,
                    selected = item in selection,
                    index = index,
                    count = listing.items.size,
                    onClick = { onOpen(item) },
                    onLongClick = { onSelect(item) },
                )
            }
        }
    }
}

@Composable
private fun FileRow(
    item: FileItem,
    selected: Boolean,
    index: Int,
    count: Int,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
) {
    val summary = fileSummary(LocalContext.current, item)

    SegmentedListItem(
        onClick = onClick,
        shapes = betterSegmentedShapes(index, count),
        leadingContent = {
            if (selected) {
                Icon(
                    imageVector = FileIcons.Selected,
                    contentDescription = stringResource(R.string.files_selected_desc),
                    modifier = Modifier.padding(8.dp),
                )
            } else {
                FileIcon(item)
            }
        },
        supportingContent = if (summary.isNotEmpty()) {
            { Text(text = summary) }
        } else {
            null
        },
        onLongClick = onLongClick,
        onLongClickLabel = stringResource(R.string.files_action_select),
        colors = if (selected) {
            ListItemDefaults.segmentedColors(
                containerColor = MaterialTheme.colorScheme.secondaryContainer,
            )
        } else {
            PreferenceDefaults.preferenceColors()
        },
        content = {
            Text(text = item.name, maxLines = 2, overflow = TextOverflow.MiddleEllipsis)
        },
    )
}

private fun fileSummary(context: Context, item: FileItem): String = listOfNotNull(
    if (item.size >= 0 && !item.isDir) {
        Formatter.formatShortFileSize(context, item.size)
    } else {
        null
    },
    if (item.modified > 0) {
        DateUtils.formatDateTime(
            context,
            item.modified,
            DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_YEAR or
                    DateUtils.FORMAT_ABBREV_MONTH,
        )
    } else {
        null
    },
).joinToString(" · ")

@Composable
private fun FileIcon(item: FileItem) {
    val context = LocalContext.current
    val size = 40.dp
    val sizePixels = with(LocalDensity.current) { size.roundToPx() }

    val thumbnail by produceState(ImageLoader.cachedThumbnail(item), item) {
        if (value == null && ImageLoader.hasThumbnail(item)) {
            value = ImageLoader.loadThumbnail(context, item, sizePixels)
        }
    }

    val image = thumbnail
    if (image != null) {
        Image(
            bitmap = image,
            contentDescription = null,
            modifier = Modifier.size(size).clip(RoundedCornerShape(6.dp)),
            contentScale = ContentScale.Crop,
        )
    } else {
        Icon(
            imageVector = when {
                item.isDir -> FileIcons.Folder
                item.isImage -> FileIcons.Image
                item.mimeType.startsWith("video/") -> FileIcons.Movie
                item.mimeType.startsWith("audio/") -> FileIcons.Audio
                else -> FileIcons.File
            },
            contentDescription = null,
            modifier = Modifier.padding(8.dp),
        )
    }
}

@Composable
private fun NameDialog(
    title: String,
    initialName: String,
    check: (String) -> String?,
    onSelect: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val state = rememberTextFieldState(initialName)
    val name = state.text.toString().trim()
    val error = if (name.isEmpty()) null else check(name)

    AlertDialog(
        title = { Text(text = title) },
        text = {
            OutlinedTextField(
                state = state,
                label = { Text(text = stringResource(R.string.files_name)) },
                isError = error != null,
                supportingText = error?.let { { Text(text = it) } },
            )
        },
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(
                onClick = { onSelect(name) },
                enabled = name.isNotEmpty() && error == null,
            ) {
                Text(text = stringResource(android.R.string.ok))
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(android.R.string.cancel))
            }
        },
    )
}

@Composable
private fun ConfirmDialog(
    title: String,
    message: String,
    confirm: String,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    AlertDialog(
        title = { Text(text = title) },
        text = { Text(text = message) },
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = onConfirm) {
                Text(text = confirm)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(android.R.string.cancel))
            }
        },
    )
}

@Composable
private fun ConflictDialog(pending: PendingPaste, onSelect: (Conflict?) -> Unit) {
    var showReplaceWarning by rememberSaveable { mutableStateOf(false) }

    AlertDialog(
        title = { Text(text = stringResource(R.string.files_conflict_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(text = pluralStringResource(
                    R.plurals.files_conflict_desc, pending.existing, pending.existing))
                Button(onClick = { onSelect(Conflict.KEEP_BOTH) }) {
                    Text(text = stringResource(R.string.files_conflict_keep_both))
                }
                TextButton(onClick = { onSelect(Conflict.SKIP) }) {
                    Text(text = stringResource(R.string.files_conflict_skip))
                }
                TextButton(
                    onClick = {
                        if (showReplaceWarning) {
                            onSelect(Conflict.REPLACE)
                        } else {
                            showReplaceWarning = true
                        }
                    },
                ) {
                    Text(text = stringResource(if (showReplaceWarning) {
                        R.string.files_conflict_replace_confirm
                    } else {
                        R.string.files_conflict_replace
                    }))
                }
            }
        },
        onDismissRequest = { onSelect(null) },
        confirmButton = {
            TextButton(onClick = { onSelect(null) }) {
                Text(text = stringResource(android.R.string.cancel))
            }
        },
    )
}

@Composable
private fun FailuresDialog(failures: List<TransferFailure>, onDismiss: () -> Unit) {
    AlertDialog(
        title = { Text(text = stringResource(R.string.files_transfer_failed_title)) },
        text = {
            PreferenceColumn(fillScreen = false) {
                itemsIndexed(failures) { _, failure ->
                    Column(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp)) {
                        if (failure.name.isNotEmpty()) {
                            Text(
                                text = failure.name,
                                style = MaterialTheme.typography.titleSmall,
                            )
                        }
                        Text(text = failure.message)
                    }
                }
            }
        },
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(android.R.string.ok))
            }
        },
    )
}
