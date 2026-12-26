/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.common

import android.content.Context
import android.text.format.DateUtils
import android.text.format.Formatter
import android.util.Log
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.files.FileIcons
import com.chiller3.rsaf.rclone.RcloneProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private const val TAG = "CommonScreen"

/** The state of all copies or null while it is being loaded. */
@Composable
private fun commonClouds(status: CommonStatus): List<CommonCloud>? {
    val context = LocalContext.current

    // Loading this again whenever the progress changes would be a waste.
    val clouds by produceState<List<CommonCloud>?>(null, status.copy(bytes = 0)) {
        try {
            value = withContext(Dispatchers.IO) { CommonSync.load(context) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Log.w(TAG, "Failed to load clouds", e)
        }
    }

    return clouds
}

/** Tells in one line whether all copies are up to date. */
@Composable
fun CommonStatusCard(onClick: () -> Unit) {
    val context = LocalContext.current
    val status by CommonSync.status.collectAsStateWithLifecycle()
    val clouds = commonClouds(status) ?: return
    val failed = status.running == null && clouds.any { it.error != null }

    Surface(
        onClick = onClick,
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = 16.dp, top = 4.dp, end = 16.dp, bottom = 8.dp),
        shape = RoundedCornerShape(16.dp),
        color = if (failed) {
            MaterialTheme.colorScheme.errorContainer
        } else {
            MaterialTheme.colorScheme.secondaryContainer
        },
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (status.running != null) {
                CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp)
            } else {
                Icon(
                    imageVector = FileIcons.Sync,
                    contentDescription = null,
                    modifier = Modifier.size(20.dp),
                )
            }
            Text(
                text = commonSummary(context, status, clouds),
                modifier = Modifier.weight(1f),
                style = MaterialTheme.typography.bodyMedium,
            )
        }
    }
}

private fun cloudSummary(context: Context, status: CommonStatus, cloud: CommonCloud): String =
    if (status.running == cloud.name && !cloud.isMain) {
        context.getString(
            R.string.common_cloud_running, Formatter.formatShortFileSize(context, status.bytes))
    } else if (cloud.error != null) {
        cloud.error
    } else if (cloud.isMain) {
        context.getString(R.string.common_cloud_main)
    } else if (cloud.lastSuccess == 0L) {
        context.getString(R.string.common_cloud_none)
    } else {
        context.getString(
            R.string.common_cloud_done,
            DateUtils.formatDateTime(
                context,
                cloud.lastSuccess,
                DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or
                        DateUtils.FORMAT_ABBREV_MONTH,
            ),
        )
    }

/** Shows the state of every copy, along with the few settings that exist. */
@Composable
fun CommonDialog(onRemoved: () -> Unit, onDismiss: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val prefs = remember { Preferences(context) }
    val status by CommonSync.status.collectAsStateWithLifecycle()
    val clouds = commonClouds(status).orEmpty()
    var wifiOnly by remember { mutableStateOf(prefs.commonWifiOnly) }
    var confirmRemove by remember { mutableStateOf(false) }

    if (confirmRemove) {
        AlertDialog(
            title = { Text(text = stringResource(R.string.common_remove)) },
            text = { Text(text = stringResource(R.string.common_remove_desc)) },
            onDismissRequest = { confirmRemove = false },
            confirmButton = {
                TextButton(
                    onClick = {
                        scope.launch {
                            withContext(Dispatchers.IO) {
                                CommonSync.cancel()
                                CommonFolder.remove()
                                prefs.resetCommon()
                            }
                            CommonSyncJob.cancel(context)
                            RcloneProvider.notifyRootsChanged(context)
                            onRemoved()
                            onDismiss()
                        }
                    },
                ) {
                    Text(text = stringResource(R.string.common_remove))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmRemove = false }) {
                    Text(text = stringResource(android.R.string.cancel))
                }
            },
        )
        return
    }

    AlertDialog(
        title = { Text(text = stringResource(R.string.common_title)) },
        text = {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                for (cloud in clouds) {
                    Column {
                        Text(text = cloud.name, fontWeight = FontWeight.SemiBold)
                        Text(
                            text = cloudSummary(context, status, cloud),
                            color = if (cloud.error != null && status.running != cloud.name) {
                                MaterialTheme.colorScheme.error
                            } else {
                                MaterialTheme.colorScheme.onSurfaceVariant
                            },
                        )
                    }
                }

                if (status.running != null) {
                    OutlinedButton(onClick = { CommonSync.cancel() }) {
                        Text(text = stringResource(R.string.common_sync_stop))
                    }
                } else {
                    OutlinedButton(onClick = { CommonSync.request(context) }) {
                        Text(text = stringResource(R.string.common_sync_now))
                    }
                }

                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .toggleable(
                            value = wifiOnly,
                            role = Role.Switch,
                            onValueChange = {
                                wifiOnly = it
                                prefs.commonWifiOnly = it
                            },
                        ),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = stringResource(R.string.common_wifi_only),
                        modifier = Modifier.weight(1f),
                    )
                    Switch(checked = wifiOnly, onCheckedChange = null)
                }

                Text(
                    text = stringResource(R.string.common_dialog_desc),
                    style = MaterialTheme.typography.bodySmall,
                )

                TextButton(onClick = { confirmRemove = true }) {
                    Text(
                        text = stringResource(R.string.common_remove),
                        color = MaterialTheme.colorScheme.error,
                    )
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
