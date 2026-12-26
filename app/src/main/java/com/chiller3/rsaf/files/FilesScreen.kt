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
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.plus
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.ScaffoldDefaults
import androidx.compose.material3.SegmentedListItem
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.chiller3.rsaf.R
import com.chiller3.rsaf.common.CommonDialog
import com.chiller3.rsaf.common.CommonStatusCard
import com.chiller3.rsaf.setup.SetupType
import com.chiller3.rsaf.ui.AppScreen
import com.chiller3.rsaf.ui.PreferenceColumn
import com.chiller3.rsaf.ui.PreferenceDefaults
import com.chiller3.rsaf.ui.betterSegmentedShapes
import com.chiller3.rsaf.ui.theme.Icons

private sealed interface FilesDialog {
    data object PhoneAccess : FilesDialog

    data object CreateDir : FilesDialog

    data object Common : FilesDialog

    data object Sort : FilesDialog

    data class Rename(val item: FileItem) : FilesDialog

    data object Delete : FilesDialog
}

@Composable
fun FilesScreen(
    viewModel: FilesViewModel,
    onCreateCommon: () -> Unit,
    onSettings: () -> Unit,
) {
    val context = LocalContext.current

    val home by viewModel.home.collectAsStateWithLifecycle()
    val tab by viewModel.tab.collectAsStateWithLifecycle()
    val dir by viewModel.dir.collectAsStateWithLifecycle()
    val phoneHintHidden by viewModel.phoneHintHidden.collectAsStateWithLifecycle()
    val commonHintHidden by viewModel.commonHintHidden.collectAsStateWithLifecycle()
    val path by viewModel.path.collectAsStateWithLifecycle()
    val listing by viewModel.listing.collectAsStateWithLifecycle()
    val selection by viewModel.selection.collectAsStateWithLifecycle()
    val clipboard by viewModel.clipboard.collectAsStateWithLifecycle()
    val pendingPaste by viewModel.pendingPaste.collectAsStateWithLifecycle()
    val viewing by viewModel.viewing.collectAsStateWithLifecycle()
    val busy by viewModel.busy.collectAsStateWithLifecycle()
    val failures by viewModel.failures.collectAsStateWithLifecycle()
    val order by viewModel.order.collectAsStateWithLifecycle()
    val search by viewModel.search.collectAsStateWithLifecycle()
    val showHidden by viewModel.showHidden.collectAsStateWithLifecycle()
    val transfer by TransferService.state.collectAsStateWithLifecycle()

    var dialog by remember { mutableStateOf<FilesDialog?>(null) }
    val stateHolder = rememberSaveableStateHolder()

    // The accounts and the access to the device can change in other activities.
    LifecycleResumeEffect(Unit) {
        viewModel.refreshHome()
        onPauseOrDispose {}
    }

    BackHandler(
        enabled = path.isNotEmpty() || selection.isNotEmpty() || viewing != null
                || search != null || tab != home.startTab,
    ) {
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

    // This is null if a folder that was found is shown.
    val searching = search?.takeIf { it.depth == path.size }
    val folder = path.lastOrNull()
    // Selected files can be in different places.
    val anyCloud = selection.any { FileStore.of(context, it.uri) is CloudStore }
    val allCloud = selection.all { FileStore.of(context, it.uri) is CloudStore }

    AppScreen(
        title = {
            if (searching != null && selection.isEmpty()) {
                SearchField(query = searching.query, onQuery = viewModel::setSearchQuery)
            } else {
                Text(
                    text = when {
                        // There is not much space next to the buttons.
                        selection.isNotEmpty() -> selection.size.toString()
                        folder != null -> folder.name
                        else -> stringResource(R.string.files_title)
                    },
                    maxLines = 1,
                    overflow = TextOverflow.MiddleEllipsis,
                )
            }
        },
        onBack = if (folder != null || searching != null || selection.isNotEmpty()) {
            { viewModel.goBack() }
        } else {
            null
        },
        backIsExit = selection.isNotEmpty(),
        // The keyboard must not cover the search results.
        contentWindowInsets = if (searching != null) {
            ScaffoldDefaults.contentWindowInsets.union(WindowInsets.ime)
        } else {
            ScaffoldDefaults.contentWindowInsets
        },
        actions = {
            if (selection.isNotEmpty()) {
                SelectionActions(
                    selection = selection,
                    enabled = !busy,
                    canDownload = allCloud,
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
                    onShowParent = if (searching != null) viewModel::openParent else null,
                )
            } else {
                if (searching == null) {
                    IconButton(onClick = viewModel::startSearch) {
                        Icon(
                            imageVector = FileIcons.Search,
                            contentDescription = stringResource(R.string.files_search),
                        )
                    }
                }

                FolderActions(
                    showHidden = showHidden,
                    onShowHidden = viewModel::setShowHidden,
                    onRefresh = viewModel::refresh,
                )

                if (folder == null && searching == null) {
                    IconButton(onClick = onSettings) {
                        Icon(
                            imageVector = FileIcons.Settings,
                            contentDescription = stringResource(R.string.files_action_settings),
                        )
                    }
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

        Column(modifier = Modifier.fillMaxSize()) {
            if (searching != null) {
                if (searching.canChoose) {
                    SearchScope(searching.everywhere, viewModel::setSearchEverywhere)
                }
            } else if (folder == null) {
                TabRow(home = home, tab = tab, onSelect = viewModel::setTab)

                if (tab == FilesTab.Common && home.common != null) {
                    CommonStatusCard(onClick = { dialog = FilesDialog.Common })
                }
            }

            // Remember the scroll position of every opened folder.
            val key = "$tab\n" + path.joinToString("\n") { it.uri.toString() } +
                    searching?.let { "\n${it.everywhere} ${it.query}" }.orEmpty()
            stateHolder.SaveableStateProvider(key) {
                FolderContent(
                    listing = listing,
                    clouds = home.clouds,
                    common = home.common,
                    selection = selection,
                    order = order,
                    onSort = { dialog = FilesDialog.Sort },
                    emptyText = stringResource(when {
                        searching == null -> R.string.files_empty
                        searching.query.isBlank() -> R.string.files_search_start
                        else -> R.string.files_search_none
                    }),
                    hints = if (folder == null && searching == null && home.loaded) {
                        hints(
                            home = home,
                            tab = tab,
                            phoneHintHidden = phoneHintHidden,
                            onPhoneAccess = { dialog = FilesDialog.PhoneAccess },
                            onHidePhoneHint = viewModel::hidePhoneHint,
                            commonHintHidden = commonHintHidden,
                            onCreateCommon = onCreateCommon,
                            onHideCommonHint = viewModel::hideCommonHint,
                            onSettings = onSettings,
                        )
                    } else {
                        emptyList()
                    },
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
        FilesDialog.Common -> CommonDialog(
            onRemoved = viewModel::refreshHome,
            onDismiss = { dialog = null },
        )
        FilesDialog.Sort -> SortDialog(
            order = order,
            onOrder = viewModel::setOrder,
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
            message = stringResource(if (anyCloud) {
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
    onShowParent: ((FileItem) -> Unit)?,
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

        if (single != null && onShowParent != null) {
            MenuItem(stringResource(R.string.files_action_show_parent)) {
                dismiss()
                onShowParent(single)
            }
        }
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
    showHidden: Boolean,
    onShowHidden: (Boolean) -> Unit,
    onRefresh: () -> Unit,
) {
    MenuButton(FileIcons.More, stringResource(R.string.files_action_more)) { dismiss ->
        MenuItem(stringResource(R.string.files_action_refresh)) {
            dismiss()
            onRefresh()
        }
        MenuItem(stringResource(R.string.files_show_hidden), checked = showHidden) {
            dismiss()
            onShowHidden(!showHidden)
        }
    }
}

/** The title while searching. */
@Composable
private fun SearchField(query: String, onQuery: (String) -> Unit) {
    val state = rememberTextFieldState(query)
    val focusRequester = remember { FocusRequester() }
    val keyboard = LocalSoftwareKeyboardController.current

    LaunchedEffect(Unit) {
        // The keyboard would cover the results when going back to them.
        if (query.isEmpty()) {
            focusRequester.requestFocus()
        }
        snapshotFlow { state.text.toString() }.collect { onQuery(it) }
    }

    TextField(
        state = state,
        modifier = Modifier.fillMaxWidth().focusRequester(focusRequester),
        placeholder = { Text(text = stringResource(R.string.files_search_hint)) },
        trailingIcon = if (state.text.isNotEmpty()) {
            {
                IconButton(
                    onClick = {
                        state.clearText()
                        focusRequester.requestFocus()
                    },
                ) {
                    Icon(
                        imageVector = Icons.Close,
                        contentDescription = stringResource(R.string.files_search_clear),
                    )
                }
            }
        } else {
            null
        },
        lineLimits = TextFieldLineLimits.SingleLine,
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        // The results are already shown.
        onKeyboardAction = { keyboard?.hide() },
        colors = TextFieldDefaults.colors(
            focusedContainerColor = Color.Transparent,
            unfocusedContainerColor = Color.Transparent,
            focusedIndicatorColor = Color.Transparent,
            unfocusedIndicatorColor = Color.Transparent,
        ),
    )
}

@Composable
private fun SearchScope(everywhere: Boolean, onSelect: (Boolean) -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for ([value, label] in listOf(
            false to R.string.files_search_here,
            true to R.string.files_search_everywhere,
        )) {
            FilterChip(
                selected = value == everywhere,
                onClick = { onSelect(value) },
                label = { Text(text = stringResource(label)) },
            )
        }
    }
}

/** Shows how the files are sorted. */
@Composable
private fun SortButton(order: FileOrder, onClick: () -> Unit) {
    val name = stringResource(order.sort.label)
    val direction = stringResource(order.direction)
    val description = stringResource(R.string.files_sort_desc, name, direction)

    TextButton(
        onClick = onClick,
        modifier = Modifier.semantics { contentDescription = description },
    ) {
        Icon(
            imageVector = FileIcons.Sort,
            contentDescription = null,
            modifier = Modifier.padding(end = 8.dp).size(18.dp),
        )
        Text(text = "$name · $direction", maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun ChoiceRow(
    text: String,
    selected: Boolean,
    role: Role,
    onClick: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .then(if (role == Role.Checkbox) {
                Modifier.toggleable(value = selected, role = role) { onClick() }
            } else {
                Modifier.selectable(selected = selected, role = role, onClick = onClick)
            })
            .heightIn(min = 44.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (role == Role.Checkbox) {
            Checkbox(checked = selected, onCheckedChange = null)
        } else {
            RadioButton(selected = selected, onClick = null)
        }
        Text(text = text)
    }
}

/** Every change is visible right away. */
@Composable
private fun SortDialog(order: FileOrder, onOrder: (FileOrder) -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        title = { Text(text = stringResource(R.string.files_sort_title)) },
        text = {
            Column(modifier = Modifier.verticalScroll(rememberScrollState())) {
                for (sort in FileSort.entries) {
                    ChoiceRow(
                        text = stringResource(sort.label),
                        selected = sort == order.sort,
                        role = Role.RadioButton,
                        onClick = {
                            onOrder(order.copy(sort = sort, descending = sort.descendingFirst))
                        },
                    )
                }
                if (order.sort == FileSort.CREATED) {
                    Text(
                        text = stringResource(R.string.files_sort_created_desc),
                        style = MaterialTheme.typography.bodySmall,
                    )
                }

                HorizontalDivider(modifier = Modifier.padding(vertical = 8.dp))
                for (descending in listOf(
                    order.sort.descendingFirst,
                    !order.sort.descendingFirst,
                )) {
                    val option = order.copy(descending = descending)
                    ChoiceRow(
                        text = stringResource(option.direction)
                            .replaceFirstChar { it.titlecase() },
                        selected = option == order,
                        role = Role.RadioButton,
                        onClick = { onOrder(option) },
                    )
                }

                HorizontalDivider(modifier = Modifier.padding(vertical = 8.dp))
                ChoiceRow(
                    text = stringResource(R.string.files_sort_dirs_first),
                    selected = order.dirsFirst,
                    role = Role.Checkbox,
                    onClick = { onOrder(order.copy(dirsFirst = !order.dirsFirst)) },
                )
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

/** Chooses between everything and a single place. */
@Composable
private fun TabRow(home: Home, tab: FilesTab, onSelect: (FilesTab) -> Unit) {
    val tabs = buildList {
        if (home.common != null) {
            add(Triple(FilesTab.Common, FileIcons.Sync, stringResource(R.string.common_tab)))
        }
        add(Triple(FilesTab.All, FileIcons.Folder, stringResource(R.string.files_tab_all)))
        if (home.hasPhone) {
            add(Triple(
                FilesTab.Phone, FileIcons.Phone, stringResource(R.string.files_header_phone)))
        }
        for (cloud in home.clouds) {
            add(Triple(
                FilesTab.Cloud(cloud.item.name),
                if (cloud.isVault) FileIcons.Lock else FileIcons.Cloud,
                cloud.item.name,
            ))
        }
    }

    LazyRow(
        modifier = Modifier.fillMaxWidth(),
        contentPadding = PaddingValues(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        items(tabs) { [value, icon, name] ->
            val description = stringResource(R.string.files_tab_desc, name)

            FilterChip(
                selected = value == tab,
                onClick = { onSelect(value) },
                modifier = Modifier.semantics { contentDescription = description },
                label = { Text(text = name) },
                leadingIcon = {
                    Icon(
                        imageVector = icon,
                        contentDescription = null,
                        modifier = Modifier.size(18.dp),
                    )
                },
            )
        }
    }
}

/** Something that is missing for seeing all files. */
private data class Hint(
    val text: String,
    val action: String,
    val onAction: () -> Unit,
    val onHide: (() -> Unit)? = null,
)

@Composable
private fun hints(
    home: Home,
    tab: FilesTab,
    phoneHintHidden: Boolean,
    onPhoneAccess: () -> Unit,
    onHidePhoneHint: () -> Unit,
    commonHintHidden: Boolean,
    onCreateCommon: () -> Unit,
    onHideCommonHint: () -> Unit,
    onSettings: () -> Unit,
): List<Hint> = buildList {
    if (tab == FilesTab.All && home.clouds.isNotEmpty() && home.common == null
            && !commonHintHidden) {
        add(Hint(
            text = stringResource(R.string.common_hint),
            action = stringResource(R.string.common_hint_action),
            onAction = onCreateCommon,
            onHide = onHideCommonHint,
        ))
    }
    if (tab == FilesTab.All && home.clouds.isEmpty()) {
        add(Hint(
            text = stringResource(R.string.files_hint_cloud),
            action = stringResource(R.string.files_action_settings),
            onAction = onSettings,
        ))
    }
    if (tab == FilesTab.All && !home.hasPhone && !phoneHintHidden) {
        add(Hint(
            text = stringResource(R.string.files_hint_phone),
            action = stringResource(R.string.files_hint_phone_action),
            onAction = onPhoneAccess,
            onHide = onHidePhoneHint,
        ))
    }
}

@Composable
private fun HintCard(hint: Hint) {
    Surface(
        modifier = Modifier.fillMaxWidth().padding(bottom = 12.dp),
        shape = RoundedCornerShape(20.dp),
        color = MaterialTheme.colorScheme.primaryContainer,
    ) {
        Column(modifier = Modifier.padding(start = 16.dp, top = 14.dp, end = 8.dp)) {
            Text(text = hint.text)
            Row(modifier = Modifier.align(Alignment.End)) {
                hint.onHide?.let {
                    TextButton(onClick = it) {
                        Text(text = stringResource(R.string.files_action_hide))
                    }
                }
                TextButton(onClick = hint.onAction) {
                    Text(text = hint.action)
                }
            }
        }
    }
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
    clouds: List<CloudPlace>,
    common: FileItem?,
    selection: Set<FileItem>,
    order: FileOrder,
    onSort: () -> Unit,
    emptyText: String,
    hints: List<Hint>,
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
    } else if (listing.items.isEmpty() && listing.failures.isEmpty() && hints.isEmpty()) {
        Centered(contentPadding) {
            if (listing.loading) {
                CircularProgressIndicator()
            } else {
                Text(text = emptyText, textAlign = TextAlign.Center)
            }
        }
        return
    }

    val showOrigin = remember(listing.origins) {
        listing.origins.values.any { it.folder != null }
                || listing.origins.values.mapTo(hashSetOf()) { it.place }.size > 1
    }
    val state = rememberLazyListState()

    // The places are loaded one after another. Without this, the files that are added above the
    // first visible one would be scrolled out of view.
    val shown = remember { mutableStateOf(listing.items) }
    SideEffect {
        if (shown.value !== listing.items) {
            shown.value = listing.items
            if (state.firstVisibleItemIndex == 0 && state.firstVisibleItemScrollOffset == 0) {
                state.requestScrollToItem(0)
            }
        }
    }

    Column(modifier = Modifier.fillMaxSize()) {
        if (listing.loading) {
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
        }

        // The extra space prevents the button from covering the last file.
        PreferenceColumn(
            state = state,
            contentPadding = contentPadding + PaddingValues(bottom = 88.dp),
        ) {
            items(hints, key = { "hint_${it.text}" }) { HintCard(it) }

            items(listing.failures, key = { "failure_${it.place}" }) {
                HintCard(Hint(
                    text = stringResource(R.string.files_place_failed, it.place, it.message),
                    action = stringResource(R.string.files_action_retry),
                    onAction = onRetry,
                ))
            }

            if (listing.items.isNotEmpty()) {
                item(key = "sort") {
                    Box(modifier = Modifier.fillMaxWidth()) { SortButton(order, onSort) }
                }
            }

            itemsIndexed(listing.items, key = { _, item -> item.uri.toString() }) { index, item ->
                FileRow(
                    item = item,
                    isVault = CloudStore.isRoot(item),
                    origin = if (showOrigin) origin(listing, clouds, common, item) else null,
                    folder = listing.origins[item.uri]?.folder,
                    isCommon = item.uri == common?.uri,
                    selected = item in selection,
                    index = index,
                    count = listing.items.size,
                    onClick = { onOpen(item) },
                    onLongClick = { onSelect(item) },
                    created = listing.created[item.uri],
                )
            }

            if (listing.omitted > 0) {
                item(key = "omitted") {
                    Text(
                        text = pluralStringResource(
                            R.plurals.files_search_omitted, listing.omitted, listing.omitted),
                        modifier = Modifier.padding(16.dp),
                    )
                }
            }
        }
    }
}

private data class OriginLabel(val name: String, val color: Color)

/** Where a file on the start page is. Every kind of place has its own color. */
@Composable
private fun origin(
    listing: Listing,
    clouds: List<CloudPlace>,
    common: FileItem?,
    item: FileItem,
): OriginLabel {
    val origin = listing.origins[item.uri]
    val place = origin?.place
    val placeType = clouds.find { it.item.uri == place?.uri }?.type
    val dark = isSystemInDarkTheme()

    // An encrypted folder that is shown like a file.
    val isVault = place == null && CloudStore.isRoot(item)
    if (common != null && (item.uri == common.uri || place?.uri == common.uri)) {
        return OriginLabel(
            stringResource(R.string.common_title),
            if (dark) Color(0xff9bd49a) else Color(0xff256b2c),
        )
    } else if (isVault) {
        return OriginLabel(
            stringResource(R.string.setup_vault_name),
            if (dark) Color(0xffffb59f) else Color(0xffa8371b),
        )
    } else if (place == null || !CloudStore.isRoot(place)) {
        return OriginLabel(
            stringResource(R.string.files_header_phone),
            if (dark) Color(0xffc3cad6) else Color(0xff4a5568),
        )
    }

    val color = when (placeType) {
        SetupType.VAULT.rcloneType -> if (dark) Color(0xffffb59f) else Color(0xffa8371b)
        SetupType.GOOGLE_DRIVE.rcloneType -> if (dark) Color(0xffa9c7ff) else Color(0xff1a62d6)
        SetupType.KDRIVE.rcloneType -> if (dark) Color(0xff80d5cf) else Color(0xff0a7470)
        SetupType.FILEN.rcloneType -> if (dark) Color(0xffd3bbff) else Color(0xff6a3fc4)
        else -> if (dark) Color(0xffe0c38c) else Color(0xff76590f)
    }

    return OriginLabel(place.name, color)
}

@Composable
private fun FileRow(
    item: FileItem,
    isVault: Boolean,
    isCommon: Boolean,
    origin: OriginLabel?,
    /** The path of the folder that contains the file. This is only shown when searching. */
    folder: String?,
    created: Long?,
    selected: Boolean,
    index: Int,
    count: Int,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
) {
    val summary = fileSummary(LocalContext.current, item, created)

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
                FileIcon(item, isVault, isCommon)
            }
        },
        supportingContent = if (summary.isNotEmpty() || origin != null) {
            {
                Column {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        origin?.let {
                            Box(modifier = Modifier.size(8.dp).background(it.color, CircleShape))
                            Text(
                                text = it.name,
                                modifier = if (folder != null) {
                                    Modifier.widthIn(max = 140.dp)
                                } else {
                                    Modifier.weight(1f, fill = false)
                                },
                                color = it.color,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Text(
                            text = folder ?: summary,
                            modifier = if (folder != null) {
                                Modifier.weight(1f, fill = false)
                            } else {
                                Modifier
                            },
                            maxLines = 1,
                            overflow = if (folder != null) {
                                TextOverflow.StartEllipsis
                            } else {
                                TextOverflow.Ellipsis
                            },
                        )
                    }
                    if (folder != null && summary.isNotEmpty()) {
                        Text(text = summary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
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

private fun formatDate(context: Context, date: Long): String = DateUtils.formatDateTime(
    context,
    date,
    DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_YEAR or DateUtils.FORMAT_ABBREV_MONTH,
)

private fun fileSummary(context: Context, item: FileItem, created: Long?): String = listOfNotNull(
    if (item.size >= 0 && !item.isDir) {
        Formatter.formatShortFileSize(context, item.size)
    } else {
        null
    },
    if (created != null) {
        context.getString(R.string.files_created, formatDate(context, created))
    } else if (item.modified > 0) {
        formatDate(context, item.modified)
    } else {
        null
    },
).joinToString(" · ")

@Composable
private fun FileIcon(item: FileItem, isVault: Boolean, isCommon: Boolean) {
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
                isCommon -> FileIcons.Sync
                isVault -> FileIcons.Lock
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
