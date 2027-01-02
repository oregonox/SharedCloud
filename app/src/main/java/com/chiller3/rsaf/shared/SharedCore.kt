/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.content.ContentResolver
import android.content.Context
import android.graphics.Bitmap
import android.net.ConnectivityManager
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.DocumentsContract
import android.util.Log
import androidx.core.net.toUri
import com.chiller3.rsaf.BuildConfig
import com.chiller3.rsaf.Notifications
import com.chiller3.rsaf.Preferences
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.core.App
import com.chiller3.rsaf.binding.core.Host
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.files.CloudStore
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.ImageLoader
import com.chiller3.rsaf.files.OpenedFileProvider
import com.chiller3.rsaf.files.PhoneAccess
import com.chiller3.rsaf.files.FilesViewModel
import com.chiller3.rsaf.files.TransferProgress
import com.chiller3.rsaf.rclone.RcloneConfig
import com.chiller3.rsaf.rclone.RcloneProvider
import com.chiller3.rsaf.rclone.VfsCache
import com.chiller3.rsaf.setup.SecretClipboard
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.util.TimeZone
import java.util.UUID
import java.util.concurrent.Semaphore

/** What the shared code can only do while the app is visible. All functions block. */
interface SharedScreen {
    /** Show the message about an event. The data is JSON. */
    fun onEvent(name: String, data: String)

    fun hideFromScreenshots(hide: Boolean)

    fun openFile(uri: Uri, mimeType: String, choose: Boolean, writable: Boolean)

    fun shareFiles(uris: List<Uri>, mimeType: String)

    fun shareText(text: String)

    fun openUrl(url: String)

    fun openSettings()

    fun pickFiles(multiple: Boolean): List<Uri>

    /** Let the user choose where to save something. */
    fun pickTarget(name: String): Uri?

    /** Take a photo with the camera app. Returns false if the user doesn't want to. */
    fun takePhoto(target: Uri): Boolean

    fun changeAccess()

    /** Let the user choose a folder that the app can use from now on. */
    fun addFolder()
}

/**
 * The code that the apps for all systems have in common, see rcbridge/core. This is what it needs
 * from Android. All functions are called from Go's threads.
 */
class SharedCore private constructor(private val context: Context) : Host {
    companion object {
        private val TAG = SharedCore::class.java.simpleName

        private const val JPEG_QUALITY = 85
        private const val MAX_PICTURES = 4

        private var instance: SharedCore? = null

        /** The configuration must be loaded already. This must not be called from the main thread. */
        fun get(context: Context): SharedCore = synchronized(this) {
            instance ?: SharedCore(context.applicationContext).also {
                it.start()
                instance = it
            }
        }

        /** Only if it was needed before. */
        val current: SharedCore?
            get() = instance
    }

    private val prefs = Preferences(context)
    private val notifications = Notifications(context)
    private val documents = SharedDocuments(context)
    // Every picture of a cloud needs to be downloaded and decoded, so don't load too many at once.
    private val pictures = Semaphore(MAX_PICTURES)
    private val pdfPages = PdfPages()
    private val handler = Handler(Looper.getMainLooper())

    lateinit var app: App
        private set

    @Volatile
    var screen: SharedScreen? = null

    private fun start() {
        val dir = File(context.filesDir, "shared")
        val isNew = !dir.exists()

        app = App(dir.toString(), this, documents)
        if (isNew) {
            // Don't ask again for what the user has already refused.
            app.call("prefs", JSONObject()
                .put("commonHintHidden", prefs.commonHintHidden)
                .put("accessHintHidden", prefs.filesPhoneHintHidden)
                .toString())
        }
        app.start()
    }

    // The common folder.

    /** When the copies in the clouds were last known to be complete. */
    var commonTimes: Map<String, Long>
        get() {
            val times = JSONObject(app.commonTimes())
            return times.keys().asSequence().associateWith(times::getLong)
        }
        set(times) = app.setCommonTimes(JSONObject(times).toString())

    override fun syncWanted() = CommonSync.request(context)

    override fun isUploading(remote: String): Boolean = VfsCache.hasOngoingUploads(remote)

    // The configuration.

    override fun configPassword(): String = RcloneConfig.passwordForSharedCode

    override fun configChanged() {
        RcloneConfig.notifyConfigChanged()
        RcloneProvider.notifyRootsChanged(context)
    }

    override fun protect(data: ByteArray): ByteArray = throw UnsupportedOperationException()

    override fun unprotect(data: ByteArray): ByteArray = throw UnsupportedOperationException()

    // What is going on.

    override fun event(name: String, data: String) {
        try {
            when (name) {
                "progress" -> {
                    val progress = JSONObject(data).getJSONObject("progress")
                    SharedService.publish(TransferProgress(
                        name = "",
                        files = progress.getInt("files"),
                        totalFiles = progress.getInt("totalFiles"),
                        bytes = progress.getLong("bytes"),
                        totalBytes = progress.getLong("totalBytes"),
                    ))
                }
                "backup", "offline", "thumbs", "google" -> {
                    val status = JSONObject(data)
                    if (status.getBoolean("running")) {
                        SharedService.publishBackground(status.getInt("done"), status.getInt("todo"))
                    }
                }
                "transferred" -> {
                    val state = JSONObject(data)
                    val failures = state.getJSONObject("result").getJSONArray("failures").length()
                    if (failures > 0) {
                        notifications.notifyTransferFailed(failures)
                    }
                    notifyOtherApps(state.getJSONArray("changed"))
                }
            }
        } catch (e: Exception) {
            Log.w(TAG, "Failed to handle $name", e)
        }

        screen?.onEvent(name, data)
    }

    /** Other file managers may be showing these folders. */
    private fun notifyOtherApps(ids: JSONArray) {
        for (i in 0 until ids.length()) {
            val id = ids.getString(i)
            if (!isLocal(id)) {
                context.contentResolver.notifyChange(
                    DocumentsContract.buildChildDocumentsUri(BuildConfig.DOCUMENTS_AUTHORITY, id),
                    null,
                )
            }
        }
    }

    override fun working(kind: String, active: Boolean) = SharedService.setWorking(
        context,
        when (kind) {
            "connect" -> SharedWork.CONNECT
            "backup" -> SharedWork.BACKUP
            "offline" -> SharedWork.OFFLINE
            "import" -> SharedWork.IMPORT
            "thumbs" -> SharedWork.THUMBS
            else -> SharedWork.TRANSFER
        },
        active,
    )

    // The device.

    override fun device(): String {
        val places = JSONArray()
        fun add(id: String, name: String, kind: String, open: Boolean) = places.put(JSONObject()
            .put("id", id).put("name", name).put("kind", kind).put("open", open))

        for ([index, volume] in PhoneAccess.volumes(context).withIndex()) {
            if (index == 0) {
                add(volume.uri.path!!, context.getString(R.string.files_header_phone), "phone", true)
            } else {
                add(volume.uri.path!!, volume.name, "drive", true)
            }
        }
        for (folder in PhoneAccess.folders(context)) {
            add(documents.folderId(folder), folder.name, "folder", false)
        }

        return JSONObject()
            .put("platform", "android")
            .put("version", BuildConfig.VERSION_NAME)
            .put("pictures", true)
            .put("pdf", true)
            .put("places", places)
            .put("access", PhoneAccess.hasAll(context))
            .put("wifiOnly", prefs.commonWifiOnly)
            .put("zone", TimeZone.getDefault().id)
            .toString()
    }

    private fun isLocal(id: String) = id.startsWith('/')

    private fun item(id: String): FileItem = when {
        SharedDocuments.isDocument(id) -> documents.find(id)
        isLocal(id) -> FileItem(File(id).toUri(), id.substringAfterLast('/'), false)
        else -> FileItem(CloudStore.uri(id), id.substringAfterLast('/').substringAfterLast(':'), false)
    }

    /** Get a URI that other apps can be allowed to read. */
    private fun shareableUri(id: String): Uri {
        if (SharedDocuments.isDocument(id)) {
            return documents.find(id).uri
        } else if (isLocal(id)) {
            return OpenedFileProvider.uri(context, File(id))
        }

        if (app.needsCopy(id)) {
            return downloadedUri(id)
        }

        val uri = CloudStore.uri(id)
        val projection = arrayOf(DocumentsContract.Document.COLUMN_SIZE)
        val size = context.contentResolver.query(uri, projection, null, null, null)?.use {
            if (it.moveToFirst() && !it.isNull(0)) it.getLong(0) else null
        }
        if (size != null && size > 0) {
            return uri
        }

        // Android refuses to read anything if the size is unknown, which is the case for Google
        // Docs.
        return downloadedUri(id)
    }

    /** Other apps can't change this file in the cloud. */
    private fun downloadedUri(id: String): Uri {
        val dir = File(FilesViewModel.openedDir(context), UUID.randomUUID().toString())
        if (!dir.mkdirs()) {
            throw IOException(context.getString(R.string.files_error_no_access))
        }
        val file = File(dir, item(id).name)
        app.download(id, file.toString())
        return OpenedFileProvider.uri(context, file)
    }

    override fun delete(path: String) {
        if (!File(path).deleteRecursively()) {
            throw IOException(context.getString(R.string.files_error_no_access))
        }
    }

    override fun picture(id: String, size: Long): ByteArray {
        pictures.acquire()
        try {
            val bitmap = ImageLoader.loadPicture(context, item(id), size.toInt())
                ?: throw IOException("No picture available")
            val output = ByteArrayOutputStream()
            val format = if (!bitmap.hasAlpha()) {
                Bitmap.CompressFormat.JPEG
            } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                Bitmap.CompressFormat.WEBP_LOSSY
            } else {
                @Suppress("DEPRECATION")
                Bitmap.CompressFormat.WEBP
            }
            bitmap.compress(format, JPEG_QUALITY, output)
            bitmap.recycle()
            return output.toByteArray()
        } finally {
            pictures.release()
        }
    }

    // What needs the screen.

    private fun screen(): SharedScreen =
        screen ?: throw IOException(context.getString(R.string.shared_error_hidden))

    override fun open(id: String, path: String, choose: Boolean) {
        val uri = shareableUri(id)
        val isDownloaded = !isLocal(id) && uri.authority != BuildConfig.DOCUMENTS_AUTHORITY
        // Changes would get lost.
        screen().openFile(uri, item(id).mimeType, choose, !isDownloaded)
    }

    override fun openURL(url: String) = screen().openUrl(url)

    override fun pick(title: String, multiple: Boolean): String {
        val uris = screen().pickFiles(multiple)
        releasePicked(uris)
        return JSONArray(uris.map(documents::addPicked)).toString()
    }

    private fun releasePicked(newer: List<Uri>) {
        if (newer.isNotEmpty() && !SharedService.isWorking) {
            documents.releasePicked()
        }
    }

    /** Get the IDs of files from another app. Files that can't be read are left out. */
    fun receive(uris: List<Uri>): List<String> {
        releasePicked(uris)
        return uris.mapNotNull {
            try {
                documents.addPicked(it)
            } catch (e: Exception) {
                // Other apps can throw anything.
                Log.w(TAG, "Failed to receive a file", e)
                null
            }
        }
    }

    override fun save(path: String, title: String, name: String): Boolean {
        val uri = screen().pickTarget(name) ?: return false
        val output = context.contentResolver.openOutputStream(uri, "wt")
            ?: throw IOException(context.getString(R.string.files_error_no_access))
        output.use { File(path).inputStream().use { input -> input.copyTo(it) } }
        return true
    }

    override fun copySecret(text: String) {
        handler.post { SecretClipboard.copy(context, text) }
    }

    override fun hideFromScreenshots(hide: Boolean) {
        screen?.hideFromScreenshots(hide)
    }

    override fun call(method: String, input: String): String {
        val args = JSONObject(input)
        when (method) {
            "settings" -> screen().openSettings()
            "camera" -> {
                val target = OpenedFileProvider.uri(context, File(args.getString("path")))
                return screen().takePhoto(target).toString()
            }
            "pdfInfo" -> {
                val info = pdfPages.info(args.getString("path"))
                return JSONObject()
                    .put("count", info.count)
                    .put("width", info.width)
                    .put("height", info.height)
                    .toString()
            }
            "pdfPage" -> pdfPages.draw(
                args.getString("path"),
                args.getInt("page"),
                args.getInt("width"),
                File(args.getString("target")),
            )
            "pdfClose" -> pdfPages.close()
            "unmetered" -> {
                val connectivity = context.getSystemService(ConnectivityManager::class.java)
                return (connectivity.activeNetwork != null
                        && !connectivity.isActiveNetworkMetered).toString()
            }
            "background" -> BackgroundJob.arrange(
                context,
                photos = args.getBoolean("photos"),
                files = args.getBoolean("files"),
                metered = args.getBoolean("metered"),
            )
            "accessAll" -> screen().changeAccess()
            "addFolder" -> screen().addFolder()
            "removeFolder" -> PhoneAccess.folders(context)
                .find { documents.folderId(it) == args.getString("id") }
                ?.let { PhoneAccess.removeFolder(context, it) }
            "wifiOnly" -> {
                prefs.commonWifiOnly = args.getBoolean("enabled")
                if (prefs.commonDirty) {
                    // The job has to wait for another kind of network.
                    CommonSync.request(context)
                }
            }
            "share" -> {
                val ids = args.getJSONArray("ids")
                val all = (0 until ids.length()).map(ids::getString)
                val types = all.map { item(it).mimeType }.distinct()
                screen().shareFiles(all.map(::shareableUri), types.singleOrNull() ?: "*/*")
            }
            "shareText" -> screen().shareText(args.getString("text"))
            else -> throw IOException("Unknown function: $method")
        }
        return ""
    }
}
