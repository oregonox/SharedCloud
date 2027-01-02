/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.shared

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.HapticFeedbackConstants
import android.view.ViewGroup
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContract
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.viewinterop.AndroidView
import com.chiller3.rsaf.Permissions
import com.chiller3.rsaf.R
import com.chiller3.rsaf.binding.core.Core
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.files.PhoneAccess
import com.chiller3.rsaf.settings.SettingsActivity
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.IOException
import java.io.InputStream
import java.util.concurrent.CancellationException
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ExecutionException
import java.util.concurrent.Executors
import kotlin.concurrent.thread

/**
 * Shows the interface that the apps for all systems have in common, see rcbridge/core/ui. It is a
 * page that is part of the app. It never loads anything from the internet and is only able to do
 * what [App.call] allows.
 *
 * This must be created before the activity is started.
 */
class SharedPage(
    private val activity: ComponentActivity,
    private val onHideFromScreenshots: (Boolean) -> Unit,
) : SharedScreen {
    companion object {
        private val TAG = SharedPage::class.java.simpleName

        // This name is reserved for exactly this purpose, so it does not exist on the internet.
        private const val HOST = "appassets.androidplatform.net"
        private const val START = "https://$HOST/"

        // The same as the ones of the page.
        private val LIGHT_GROUND = Color(0xffeeedf4)
        private val DARK_GROUND = Color(0xff121318)

        private const val MEDIA = "/media"
        private val PICTURES = setOf("/cover", "/image", "/photo", "/thumbnail")

        private val HEADERS = mapOf(
            "Cache-Control" to "no-store",
            "X-Content-Type-Options" to "nosniff",
        )
    }

    private val handler = Handler(Looper.getMainLooper())
    private val executor = Executors.newCachedThreadPool()

    // Only accessed on the main thread.
    private var webView: WebView? = null
    private var isReady = false
    private var target: String? = null

    private val back = object : OnBackPressedCallback(true) {
        override fun handleOnBackPressed() {
            val webView = webView
            if (webView == null || !isReady) {
                leave()
                return
            }
            // Only the page knows whether there is something to go back to.
            webView.evaluateJavascript("appBack()") { result ->
                if (result != "true") {
                    leave()
                }
            }
        }

        private fun leave() {
            if (SharedService.isWorking) {
                // Closing the activity would also end the access to files from other apps.
                activity.moveTaskToBack(true)
                return
            }
            isEnabled = false
            activity.onBackPressedDispatcher.onBackPressed()
            isEnabled = true
        }
    }

    // The activity.

    fun onCreate() {
        activity.onBackPressedDispatcher.addCallback(activity, back)
    }

    /** Other apps and the settings may have changed something in the meantime. */
    fun onResume() {
        run("appResumed()")
        checkCommon()
    }

    fun onDestroy() {
        SharedCore.current?.let {
            if (it.screen === this) {
                it.screen = null
            }
        }
        cancelRequests()
        executor.shutdown()
        webView?.destroy()
        webView = null
    }

    private fun checkCommon() {
        thread(name = "SharedPage-check") {
            try {
                CommonSync.claim(activity)
                SharedCore.get(activity).app.checkCommon()
            } catch (e: Exception) {
                Log.w(TAG, "Failed to check the common folder", e)
            }
        }
    }

    /** Show a place as soon as possible. */
    fun open(remote: String?, common: Boolean) {
        val place = when {
            common -> JSONObject().put("page", "common")
            remote != null -> JSONObject().put("page", "dir").put("id", "$remote:")
            else -> return
        }
        target = "appShow($place)"
        showTarget()
    }

    /** Another app wants to save something here. */
    fun receive(uris: List<Uri>, text: String?, name: String?) {
        executor.execute {
            val files = try {
                CommonSync.claim(activity)
                SharedCore.get(activity).receive(uris)
            } catch (e: Exception) {
                Log.w(TAG, "Failed to receive files", e)
                emptyList()
            }
            val received = JSONObject()
                .put("files", JSONArray(files))
                .put("failed", uris.size - files.size)
                .put("text", text ?: "")
                .put("name", name ?: "")
            handler.post {
                target = "appReceive($received)"
                showTarget()
            }
        }
    }

    private fun showTarget() {
        if (isReady) {
            target?.let(::run)
            target = null
        }
    }

    private fun run(script: String) {
        if (isReady) {
            webView?.evaluateJavascript(script, null)
        }
    }

    // The page.

    @Composable
    fun Content() {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(if (isSystemInDarkTheme()) DARK_GROUND else LIGHT_GROUND)
                .safeDrawingPadding(),
        ) {
            AndroidView(
                factory = { webView ?: createWebView().also { webView = it } },
                modifier = Modifier.fillMaxSize(),
            )
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createWebView() = WebView(activity).apply {
        layoutParams = ViewGroup.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        // Otherwise, there is a white flash in the dark theme.
        setBackgroundColor(android.graphics.Color.TRANSPARENT)
        overScrollMode = WebView.OVER_SCROLL_NEVER

        settings.apply {
            javaScriptEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            blockNetworkLoads = true
            cacheMode = WebSettings.LOAD_NO_CACHE
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            setGeolocationEnabled(false)
            setSupportZoom(false)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                isAlgorithmicDarkeningAllowed = false
            }
        }

        webViewClient = Client()
        addJavascriptInterface(Bridge(), "mesdrives")
        loadUrl(START)
    }

    private inner class Client : WebViewClient() {
        // There are no links. Whatever this is, it's not the page.
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

        override fun shouldInterceptRequest(
            view: WebView,
            request: WebResourceRequest,
        ): WebResourceResponse {
            val url = request.url
            if (url.scheme != "https" || url.host != HOST || request.method != "GET") {
                Log.w(TAG, "Blocked request")
                return respond(403, "Forbidden", "text/plain", ByteArray(0))
            }

            val path = url.path ?: "/"
            val id = url.getQueryParameter("id") ?: ""
            if (path in PICTURES) {
                // This function is only called for one request at a time. A photo in a cloud
                // would block everything else, but streams are read at the same time. The
                // page recognizes the real type of a picture by itself.
                val size = url.getQueryParameter("size")?.toLongOrNull() ?: 0
                val modified = url.getQueryParameter("v")?.toLongOrNull() ?: 0
                return respond(200, "OK", "image/jpeg", PictureStream {
                    SharedCore.get(activity).app.loadPicture(path, id, size, modified).data
                })
            }

            if (path == MEDIA) {
                return media(id, url.getQueryParameter("size")?.toLongOrNull() ?: 0,
                    request.requestHeaders.entries.find { it.key.equals("Range", true) }?.value)
            }

            return try {
                val resource = SharedCore.get(activity).app.load(path, id)
                respond(200, "OK", resource.type, resource.data)
            } catch (e: Exception) {
                Log.d(TAG, "Failed to load a resource", e)
                respond(404, "Not Found", "text/plain", ByteArray(0))
            }
        }

        // Only a part of the video, see media.go. The page asks for the next one then.
        private fun media(id: String, size: Long, range: String?): WebResourceResponse {
            val start = Core.mediaStart(range ?: "")
            if (start !in 0..<size) {
                return respond(404, "Not Found", "text/plain", ByteArray(0))
            }
            val end = minOf(size, start + Core.MediaPart)
            val stream = PictureStream {
                SharedCore.get(activity).app.loadMedia(id, size, start)
            }
            return respond(206, "Partial Content", "video/mp4", stream).apply {
                responseHeaders = HEADERS + mapOf(
                    "Accept-Ranges" to "bytes",
                    "Content-Range" to "bytes $start-${end - 1}/$size",
                    "Content-Length" to (end - start).toString(),
                )
            }
        }

        private fun respond(code: Int, reason: String, type: String, data: ByteArray) =
            respond(code, reason, type, ByteArrayInputStream(data))

        private fun respond(code: Int, reason: String, type: String, data: InputStream) =
            WebResourceResponse(
                type.substringBefore(';'),
                if ("charset" in type) "utf-8" else null,
                code,
                reason,
                HEADERS,
                data,
            )

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            Log.w(TAG, "Renderer is gone (crashed: ${detail.didCrash()})")
            isReady = false
            webView = null
            activity.recreate()
            return true
        }
    }

    /**
     * Loads a picture or a part of a video when it is read for the first time.
     *
     * WebView skips the part before the position that the page has asked for, even if the response
     * says that it starts there. So this only pretends to skip something.
     */
    private class PictureStream(private val load: () -> ByteArray) : InputStream() {
        private val data by lazy {
            try {
                ByteArrayInputStream(load())
            } catch (e: Exception) {
                Log.d(TAG, "Failed to load a picture", e)
                throw IOException(e)
            }
        }

        override fun skip(n: Long): Long = n

        override fun read(): Int = data.read()

        override fun read(buffer: ByteArray, offset: Int, length: Int): Int =
            data.read(buffer, offset, length)
    }

    /** The only functions that the page can use. They are called from another thread. */
    private inner class Bridge {
        @JavascriptInterface
        fun call(id: Int, method: String, input: String) {
            executor.execute {
                val output = try {
                    CommonSync.claim(activity)
                    SharedCore.get(activity).run {
                        screen = this@SharedPage
                        app.call(method, input)
                    }
                } catch (e: Exception) {
                    Log.e(TAG, "Failed to call $method", e)
                    JSONObject().put("error", activity.getString(R.string.shared_error_start))
                        .toString()
                }
                handler.post {
                    webView?.evaluateJavascript("appReply($id, ${JSONObject.quote(output)})", null)
                }
            }
        }

        /** The page is able to receive events from now on. */
        @JavascriptInterface
        fun ready() {
            handler.post {
                isReady = true
                onHideFromScreenshots(false)
                showTarget()
            }
        }

        @JavascriptInterface
        fun vibrate() {
            handler.post { webView?.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS) }
        }
    }

    override fun onEvent(name: String, data: String) {
        handler.post { run("appEvent(${JSONObject.quote(name)}, $data)") }
    }

    override fun hideFromScreenshots(hide: Boolean) {
        handler.post { onHideFromScreenshots(hide) }
    }

    // Other apps. All of these are called from other threads and wait for the user.

    private val requests = HashSet<CompletableFuture<*>>()

    private fun cancelRequests() = synchronized(requests) {
        requests.forEach { it.cancel(false) }
        requests.clear()
    }

    /** Start something on the main thread and wait for its result. */
    private fun <T> request(block: (CompletableFuture<T>) -> Unit): T {
        val future = CompletableFuture<T>()
        synchronized(requests) { requests.add(future) }

        handler.post {
            try {
                if (activity.isDestroyed) {
                    future.cancel(false)
                } else {
                    block(future)
                }
            } catch (e: Exception) {
                future.completeExceptionally(e)
            }
        }

        try {
            return future.get()
        } catch (e: ExecutionException) {
            throw e.cause as? IOException ?: IOException(e.cause?.message ?: "", e.cause)
        } catch (e: CancellationException) {
            throw IOException(activity.getString(R.string.shared_error_hidden), e)
        } finally {
            synchronized(requests) { requests.remove(future) }
        }
    }

    /** Something that can be shown only once at the same time. */
    private inner class Question<I, O>(contract: ActivityResultContract<I, O>) {
        private var future: CompletableFuture<O>? = null
        private val launcher: ActivityResultLauncher<I> =
            activity.registerForActivityResult(contract) {
                future?.complete(it)
                future = null
            }

        fun ask(input: I, errorId: Int = R.string.files_error_no_app): O =
            request { ask(input, errorId, it) }

        private fun ask(input: I, errorId: Int, answer: CompletableFuture<O>) {
            if (future != null) {
                throw IOException(activity.getString(R.string.shared_error_busy))
            }
            future = answer
            try {
                launcher.launch(input)
            } catch (e: ActivityNotFoundException) {
                future = null
                throw IOException(activity.getString(errorId), e)
            }
        }
    }

    /** The camera app is only allowed to write to this single file. */
    private class TakePhoto : ActivityResultContracts.TakePicture() {
        override fun createIntent(context: Context, input: Uri): Intent =
            super.createIntent(context, input).apply {
                clipData = ClipData.newRawUri(null, input)
                addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
            }
    }

    private val pickFile = Question(ActivityResultContracts.OpenDocument())
    private val pickFiles = Question(ActivityResultContracts.OpenMultipleDocuments())
    private val pickFolder = Question(ActivityResultContracts.OpenDocumentTree())
    private val takePhoto = Question(TakePhoto())
    private val createFile =
        Question(ActivityResultContracts.CreateDocument("application/octet-stream"))
    private val openPage = Question(ActivityResultContracts.StartActivityForResult())
    private val askPermissions = Question(ActivityResultContracts.RequestMultiplePermissions())

    override fun pickFiles(multiple: Boolean): List<Uri> = if (multiple) {
        pickFiles.ask(arrayOf("*/*"))
    } else {
        listOfNotNull(pickFile.ask(arrayOf("*/*")))
    }

    override fun takePhoto(target: Uri): Boolean =
        takePhoto.ask(target, R.string.shared_error_no_camera)

    override fun pickTarget(name: String): Uri? = createFile.ask(name)

    override fun addFolder() {
        pickFolder.ask(null)?.let { PhoneAccess.addFolder(activity, it) }
    }

    override fun changeAccess() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R && !PhoneAccess.hasAll(activity)) {
            if (askPermissions.ask(PhoneAccess.LEGACY_PERMISSIONS).all { it.value }) {
                return
            }
        }

        try {
            openPage.ask(PhoneAccess.settingsIntent(activity))
        } catch (e: IOException) {
            if (e.cause !is ActivityNotFoundException) {
                throw e
            }
            openPage.ask(Permissions.getAppInfoIntent(activity))
        }
    }

    private fun start(intent: Intent, errorId: Int) = request<Unit> {
        try {
            activity.startActivity(intent)
            it.complete(Unit)
        } catch (e: ActivityNotFoundException) {
            throw IOException(activity.getString(errorId), e)
        } catch (e: SecurityException) {
            throw IOException(activity.getString(errorId), e)
        }
    }

    override fun openFile(uri: Uri, mimeType: String, choose: Boolean, writable: Boolean) {
        val intent = Intent(Intent.ACTION_VIEW)
            .setDataAndType(uri, mimeType)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        if (writable) {
            intent.addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
        }

        start(
            if (choose) Intent.createChooser(intent, null) else intent,
            R.string.files_error_no_app,
        )
    }

    override fun shareFiles(uris: List<Uri>, mimeType: String) {
        val intent = if (uris.size == 1) {
            Intent(Intent.ACTION_SEND).putExtra(Intent.EXTRA_STREAM, uris.first())
        } else {
            Intent(Intent.ACTION_SEND_MULTIPLE)
                .putParcelableArrayListExtra(Intent.EXTRA_STREAM, ArrayList(uris))
        }

        intent.type = mimeType
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        // The permissions are only granted for what is in here.
        intent.clipData = ClipData.newRawUri(null, uris.first()).apply {
            uris.drop(1).forEach { addItem(ClipData.Item(it)) }
        }

        start(Intent.createChooser(intent, null), R.string.files_error_no_app)
    }

    override fun shareText(text: String) {
        val intent = Intent(Intent.ACTION_SEND)
            .setType("text/plain")
            .putExtra(Intent.EXTRA_TEXT, text)

        start(Intent.createChooser(intent, null), R.string.files_error_no_app)
    }

    override fun openUrl(url: String) =
        start(Intent(Intent.ACTION_VIEW, Uri.parse(url)), R.string.alert_browser_not_found)

    override fun openSettings() =
        start(Intent(activity, SettingsActivity::class.java), R.string.files_error_no_app)
}
