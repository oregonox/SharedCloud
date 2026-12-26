/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.storage.StorageManager
import android.provider.DocumentsContract
import android.provider.Settings
import android.util.Log
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.chiller3.rsaf.Permissions
import com.chiller3.rsaf.R
import java.io.File

/**
 * What the user lets the app see on the device: everything, some folders, or nothing. The choice is
 * stored by Android as permissions, so there is no other state to keep in sync.
 */
object PhoneAccess {
    private val TAG = PhoneAccess::class.java.simpleName

    /** Only used before Android 11. */
    val LEGACY_PERMISSIONS = arrayOf(
        Manifest.permission.READ_EXTERNAL_STORAGE,
        Manifest.permission.WRITE_EXTERNAL_STORAGE,
    )

    private const val TREE_FLAGS =
        Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION

    fun hasAll(context: Context): Boolean =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Environment.isExternalStorageManager()
        } else {
            Permissions.have(context, LEGACY_PERMISSIONS)
        }

    /** The page in Android's settings where the access can be granted and revoked. */
    fun settingsIntent(context: Context): Intent =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Intent(
                Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                Uri.fromParts("package", context.packageName, null),
            )
        } else {
            Permissions.getAppInfoIntent(context)
        }

    val phoneRoot: File
        @Suppress("DEPRECATION")
        get() = Environment.getExternalStorageDirectory()

    /** The internal storage and SD cards. */
    fun volumes(context: Context): List<FileItem> {
        if (!hasAll(context)) {
            return emptyList()
        }

        val phone = PhoneStore.item(phoneRoot)
            .copy(name = context.getString(R.string.files_phone_storage))
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) {
            return listOf(phone)
        }

        val others = context.getSystemService(StorageManager::class.java).storageVolumes
            .filter { !it.isPrimary && it.state == Environment.MEDIA_MOUNTED }
            .mapNotNull { volume ->
                volume.directory?.let {
                    PhoneStore.item(it).copy(name = volume.getDescription(context))
                }
            }

        return listOf(phone) + others
    }

    /** The folders that the user has chosen. */
    fun folders(context: Context): List<FileItem> = context.contentResolver.persistedUriPermissions
        .filter { it.isReadPermission && DocumentsContract.isTreeUri(it.uri) }
        .sortedBy { it.persistedTime }
        .map { FileItem(DocumentStore.rootUri(it.uri), folderName(it.uri), true) }

    // The document ID of folders in the shared storage looks like "primary:Some/Folder".
    private fun folderName(treeUri: Uri): String {
        val id = DocumentsContract.getTreeDocumentId(treeUri)
        return id.trimEnd('/').substringAfterLast('/').substringAfterLast(':').ifEmpty { id }
    }

    fun addFolder(context: Context, treeUri: Uri) =
        context.contentResolver.takePersistableUriPermission(treeUri, TREE_FLAGS)

    fun removeFolder(context: Context, folder: FileItem) {
        val treeId = DocumentsContract.getTreeDocumentId(folder.uri)
        val treeUri = DocumentsContract.buildTreeDocumentUri(folder.uri.authority, treeId)

        try {
            context.contentResolver.releasePersistableUriPermission(treeUri, TREE_FLAGS)
        } catch (e: SecurityException) {
            Log.w(TAG, "Folder was already removed", e)
        }
    }
}

/** Lets the user choose what the app can see on the device. */
@Composable
fun PhoneAccessDialog(onChanged: () -> Unit, onDismiss: () -> Unit) {
    val context = LocalContext.current
    var hasAll by remember { mutableStateOf(PhoneAccess.hasAll(context)) }
    var folders by remember { mutableStateOf(PhoneAccess.folders(context)) }

    val requestSettings = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        hasAll = PhoneAccess.hasAll(context)
        onChanged()
    }
    val openSettings = {
        try {
            requestSettings.launch(PhoneAccess.settingsIntent(context))
        } catch (_: ActivityNotFoundException) {
            requestSettings.launch(Permissions.getAppInfoIntent(context))
        }
    }
    val requestLegacyPermissions = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions(),
    ) { granted ->
        if (granted.all { it.value }) {
            hasAll = true
            onChanged()
        } else {
            openSettings()
        }
    }
    val requestFolder = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { uri ->
        if (uri != null) {
            PhoneAccess.addFolder(context, uri)
            onChanged()
            onDismiss()
        }
    }

    AlertDialog(
        title = { Text(text = stringResource(R.string.files_access_title)) },
        text = {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(text = stringResource(R.string.files_access_all_desc))
                if (hasAll) {
                    OutlinedButton(onClick = openSettings) {
                        Text(text = stringResource(R.string.files_access_all_revoke))
                    }
                } else {
                    Button(
                        onClick = {
                            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                                openSettings()
                            } else {
                                requestLegacyPermissions.launch(PhoneAccess.LEGACY_PERMISSIONS)
                            }
                        },
                    ) {
                        Text(text = stringResource(R.string.files_access_all))
                    }
                }

                Text(text = stringResource(R.string.files_access_folder_desc))
                for (folder in folders) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(text = folder.name, modifier = Modifier.weight(1f))
                        TextButton(
                            onClick = {
                                PhoneAccess.removeFolder(context, folder)
                                folders = PhoneAccess.folders(context)
                                onChanged()
                            },
                        ) {
                            Text(text = stringResource(R.string.files_action_remove))
                        }
                    }
                }
                OutlinedButton(onClick = { requestFolder.launch(null) }) {
                    Text(text = stringResource(R.string.files_access_folder))
                }
            }
        },
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(R.string.files_action_close))
            }
        },
    )
}
