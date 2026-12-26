/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import android.content.Context
import android.net.Uri
import androidx.core.content.FileProvider
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.R
import java.io.File

/** Lets the app that the user chooses open a single file of the device. */
class OpenedFileProvider : FileProvider(R.xml.opened_file_paths) {
    companion object {
        fun uri(context: Context, file: File): Uri =
            getUriForFile(context, "${BuildConfig.APPLICATION_ID}.opened", file)
    }
}
