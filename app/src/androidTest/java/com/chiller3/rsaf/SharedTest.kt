/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.accessibilityservice.AccessibilityService
import android.app.Activity
import android.app.Instrumentation
import android.app.LocaleManager
import android.app.UiAutomation
import android.app.job.JobScheduler
import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.pdf.PdfDocument
import android.graphics.pdf.PdfRenderer
import android.media.ExifInterface
import android.net.Uri
import android.os.LocaleList
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.view.InputDevice
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
import android.webkit.WebView
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.runner.lifecycle.ActivityLifecycleMonitorRegistry
import androidx.test.runner.lifecycle.Stage
import com.chiller3.rsaf.common.CommonFolder
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.files.CloudStore
import com.chiller3.rsaf.files.DocumentStore
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.FilesActivity
import com.chiller3.rsaf.files.PhoneAccess
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.shared.SharedCore
import com.chiller3.rsaf.shared.SharedDocuments
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.Calendar
import java.util.Locale
import java.util.concurrent.CompletableFuture
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

/** The interface that is also used on Windows. The code behind it has its own tests. */
@RunWith(AndroidJUnit4::class)
class SharedTest {
    companion object {
        private const val CLOUD = "Mon kDrive"
        private const val VAULT = "Archives secrètes"
        private const val PHONE = "Téléphone"
    }

    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private lateinit var appContext: Context
    private lateinit var cloudDir: File
    private lateinit var phoneDir: File

    private fun shell(command: String): String =
        ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand(command),
        ).use { it.readBytes().decodeToString() }

    @Before
    fun setUp() {
        appContext = instrumentation.targetContext
        AppLock.onAuthSuccess()

        shell("appops set --uid ${appContext.packageName} MANAGE_EXTERNAL_STORAGE allow")
        waitUntil("access") { PhoneAccess.hasAll(appContext) }

        cloudDir = File(appContext.cacheDir, "shared-test")
        cloudDir.deleteRecursively()
        assertTrue(cloudDir.mkdirs())
        phoneDir = File(PhoneAccess.phoneRoot, "Download/shared-test")
        phoneDir.deleteRecursively()
        assertTrue(phoneDir.mkdirs())

        // A synchronization from another test may have ended after it was cleaned up.
        CommonSync.cancel()
        Preferences(appContext).resetCommon()
        RcloneRpc.createRemote(CLOUD, "alias", mapOf("remote" to cloudDir.toString()))
        RcloneRpc.createRemote(VAULT, "crypt", mapOf(
            "remote" to "$CLOUD:Coffre",
            "password" to "password",
            "password2" to "password2",
        ))
        RcloneRpc.mkdir("$VAULT:")

        appContext.getSystemService(LocaleManager::class.java)
            .applicationLocales = LocaleList.forLanguageTags("fr")
    }

    @After
    fun tearDown() {
        appContext.getSystemService(LocaleManager::class.java)
            .applicationLocales = LocaleList.getEmptyLocaleList()

        CommonSync.cancel()
        CommonFolder.remove()
        Preferences(appContext).apply {
            classicFiles = false
            resetCommon()
        }
        RcloneRpc.deleteRemote(VAULT)
        RcloneRpc.deleteRemote(CLOUD)
        cloudDir.deleteRecursively()
        phoneDir.deleteRecursively()
        File(PhoneAccess.phoneRoot, ".MesDrives-corbeille").deleteRecursively()
    }

    // Everything below uses the app like a user does.

    private fun waitUntil(what: String, condition: () -> Boolean) {
        val messages = mutableSetOf<String?>()
        repeat(100) {
            if (condition()) {
                return
            }
            messages.add(shownMessages())
            Thread.sleep(200)
        }
        screenshot("erreur")
        throw AssertionError("Timed out: $what, messages: $messages")
    }

    private fun <T> onMain(block: () -> T): T {
        val result = CompletableFuture<T>()
        instrumentation.runOnMainSync {
            try {
                result.complete(block())
            } catch (e: Throwable) {
                result.completeExceptionally(e)
            }
        }
        return result.get()
    }

    private fun findWebView(view: View): WebView? = when (view) {
        is WebView -> view
        is ViewGroup -> (0 until view.childCount).firstNotNullOfOrNull {
            findWebView(view.getChildAt(it))
        }
        else -> null
    }

    private fun activity(): Activity? = ActivityLifecycleMonitorRegistry.getInstance()
        .getActivitiesInStage(Stage.RESUMED).firstOrNull { it is FilesActivity }

    private fun findWebView() = activity()?.let { findWebView(it.window.decorView) }

    private fun webView() = onMain { findWebView() }

    /** The result is JSON or null if there is no page right now. */
    private fun js(script: String): String? {
        val webView = webView() ?: return null
        val result = CompletableFuture<String?>()
        instrumentation.runOnMainSync { webView.evaluateJavascript(script, result::complete) }
        return result.get(20, TimeUnit.SECONDS)?.takeIf { it != "null" }
    }

    /**
     * Find what the user would see on the screen, preferring what is on top.
     *
     * This returns the center or null if there is none.
     */
    private fun locate(text: String, inside: String = "body"): Pair<Float, Float>? = js("""
        (() => {
            const text = ${JSONObject.quote(text)};
            const top = document.querySelector(".menu")
                ?? [...document.querySelectorAll("dialog[open]")].pop()
                ?? document.querySelector("$inside");
            const found = [...top.querySelectorAll("*")].filter(e => {
                const r = e.getBoundingClientRect();
                return r.width && r.height
                    && (e.getAttribute("aria-label") === text || e.alt === text
                        || e.textContent.trim() === text);
            }).pop();
            if (!found) {
                return null;
            }
            found.scrollIntoView({ block: "nearest", inline: "nearest" });
            const r = found.getBoundingClientRect();
            return [(r.left + r.width / 2) * devicePixelRatio,
                (r.top + r.height / 2) * devicePixelRatio];
        })()
    """)?.let {
        val position = JSONArray(it)
        position.getDouble(0).toFloat() to position.getDouble(1).toFloat()
    }

    /** Errors disappear before the test fails. */
    private fun shownMessages() = js("document.getElementById('toasts')?.innerText || null")

    private fun pageText() = js("document.body.innerText")

    private fun waitFor(text: String, inside: String = "body"): Pair<Float, Float> {
        val messages = mutableSetOf<String?>()
        repeat(100) {
            locate(text, inside)?.let { return it }
            messages.add(shownMessages())
            Thread.sleep(200)
        }
        screenshot("erreur")
        throw AssertionError(
            "'$text' not found in ${pageText()}, messages: $messages\n${recentLogs()}")
    }

    private fun recentLogs(): String = instrumentation.uiAutomation
        .executeShellCommand("logcat -d -t 150 --pid=${android.os.Process.myPid()}")
        .let { ParcelFileDescriptor.AutoCloseInputStream(it) }
        .use { it.readBytes().decodeToString() }

    private fun waitUntilGone(text: String) = waitUntil("'$text' is still visible") {
        locate(text) == null
    }

    /** The finger can be moved to other places, which are relative to where it started. */
    private fun touch(
        text: String,
        duration: Long,
        inside: String = "body",
        moves: List<Pair<Float, Float>> = emptyList(),
    ) {
        // Animations and the keyboard, which can take a while to appear, move everything.
        var position = waitFor(text, inside)
        var unchanged = 0
        waitUntil("'$text' keeps moving") {
            val previous = position
            position = waitFor(text, inside)
            unchanged = if (position == previous) unchanged + 1 else 0
            unchanged >= 3
        }
        val [x, y] = position
        val webView = webView()!!
        val location = IntArray(2)
        onMain { webView.getLocationOnScreen(location) }

        val start = SystemClock.uptimeMillis()
        fun send(action: Int, time: Long, move: Pair<Float, Float>) = MotionEvent.obtain(
            start, time, action, location[0] + x + move.first, location[1] + y + move.second, 0,
        ).let {
            it.source = InputDevice.SOURCE_TOUCHSCREEN
            assertTrue(instrumentation.uiAutomation.injectInputEvent(it, true))
            it.recycle()
        }

        send(MotionEvent.ACTION_DOWN, start, 0f to 0f)
        Thread.sleep(duration)
        for (move in moves) {
            send(MotionEvent.ACTION_MOVE, SystemClock.uptimeMillis(), move)
            Thread.sleep(40)
        }
        send(MotionEvent.ACTION_UP, SystemClock.uptimeMillis(), moves.lastOrNull() ?: (0f to 0f))
        Thread.sleep(300)
    }

    private fun tap(text: String) = touch(text, 40)

    /** The names of the clouds are also shown next to their files. */
    private fun tapTab(name: String) = touch(name, 40, "#tabs")

    /** Some parts of the settings have the same name as something in the menu. */
    private fun tapSetting(name: String) = touch(name, 40, ".settings-menu")

    /** Encrypted folders and everything else are in two different parts of the menu. */
    private fun tapPlace(name: String) {
        tapTab(if (name == VAULT) "Chiffrés" else "Drives")
        touch(name, 40, "#sidebar")
    }

    private fun hold(text: String) = touch(text, 900)

    private fun back() {
        instrumentation.uiAutomation.performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
        Thread.sleep(500)
    }

    private fun nativeTexts(): List<String> {
        val nodes = mutableListOf<AccessibilityNodeInfo>()
        instrumentation.uiAutomation.rootInActiveWindow?.let(nodes::add)
        var index = 0
        while (index < nodes.size) {
            val node = nodes[index++]
            for (i in 0 until node.childCount) {
                node.getChild(i)?.let(nodes::add)
            }
        }
        return nodes.mapNotNull { it.text?.toString() }
    }

    /** CI saves these, so the result can be looked at. */
    private fun screenshot(name: String) {
        val dir = InstrumentationRegistry.getArguments().getString("additionalTestOutputDir")
            ?: return
        // Let the loading of thumbnails and animations finish.
        Thread.sleep(1500)

        val bitmap = instrumentation.uiAutomation.takeScreenshot() ?: return
        File(dir).mkdirs()
        File(dir, "commun-$name.png").outputStream().use {
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
        }
    }

    private fun createImage(file: File) {
        val bitmap = Bitmap.createBitmap(1200, 800, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        canvas.drawColor(Color.rgb(20, 90, 160))
        canvas.drawCircle(600f, 400f, 250f, Paint().apply { color = Color.YELLOW })
        file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.JPEG, 90, it) }
    }

    private fun start(intent: Intent = Intent(appContext, FilesActivity::class.java)) =
        appContext.startActivity(intent.addFlags(
            Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))

    /** Answers instead of other apps. */
    private class OtherApps : Instrumentation.ActivityMonitor() {
        val started = LinkedBlockingQueue<Intent>()
        @Volatile
        var picked: Intent? = null
        /** Writes a photo like the camera would do. */
        @Volatile
        var camera: ((Uri) -> Unit)? = null
        @Volatile
        var cameraStarts = 0

        override fun onStartActivity(intent: Intent): Instrumentation.ActivityResult? =
            when (intent.action) {
                Intent.ACTION_OPEN_DOCUMENT, Intent.ACTION_CREATE_DOCUMENT ->
                    Instrumentation.ActivityResult(Activity.RESULT_OK, picked)
                MediaStore.ACTION_IMAGE_CAPTURE -> {
                    @Suppress("DEPRECATION")
                    val target = intent.getParcelableExtra<Uri>(MediaStore.EXTRA_OUTPUT)!!
                    assertEquals(target, intent.clipData!!.getItemAt(0).uri)
                    assertTrue(intent.flags and Intent.FLAG_GRANT_WRITE_URI_PERMISSION != 0)
                    cameraStarts++
                    val camera = camera
                    camera?.invoke(target)
                    Instrumentation.ActivityResult(
                        if (camera != null) Activity.RESULT_OK else Activity.RESULT_CANCELED, null)
                }
                Intent.ACTION_VIEW, Intent.ACTION_CHOOSER -> {
                    started.add(intent)
                    Instrumentation.ActivityResult(Activity.RESULT_OK, null)
                }
                else -> null
            }

        fun next(): Intent = started.poll(20, TimeUnit.SECONDS)
            ?: throw AssertionError("No other app was started")
    }

    private fun useOtherApps(block: (OtherApps) -> Unit) {
        val apps = OtherApps()
        instrumentation.addMonitor(apps)
        try {
            block(apps)
        } finally {
            instrumentation.removeMonitor(apps)
        }
    }

    @Test
    fun useFiles() = useOtherApps { apps ->
        createImage(File(cloudDir, "Vacances.jpg"))
        File(cloudDir, "Notes.txt").writeText("Première ligne\nDeuxième ligne")
        File(cloudDir, "Contrat.pdf").writeText("contrat")
        File(cloudDir, "Achats").mkdirs()
        File(phoneDir, "photo.txt").writeText("téléphone")
        File(phoneDir, "devis.odt").writeText("devis")

        start()
        // The files of the phone, the cloud, and the encrypted folder are visible right away.
        waitFor("Android")
        waitFor("Achats")
        waitFor(VAULT)
        screenshot("1-accueil")

        tapPlace(CLOUD)
        waitUntilGone("Android")
        waitFor("Achats")
        screenshot("2-cloud")
        // The picture was loaded by Android's code.
        waitUntil("thumbnail") {
            js("[...document.querySelectorAll('.row img')].some(i => i.naturalWidth > 0)") == "true"
        }

        tap("Notes.txt")
        waitUntil("text") { pageText()?.contains("Deuxième ligne") == true }
        screenshot("3-texte")
        back()
        tap("Vacances.jpg")
        waitUntil("photo") {
            js("[...document.querySelectorAll('.stage img')].some(i => i.naturalWidth > 0)") == "true"
        }
        screenshot("4-photo")
        back()
        waitFor("Achats")

        // Files that can't be shown are opened with other apps.
        tap("Contrat.pdf")
        waitFor("Ce PDF ne peut pas être lu. Il est peut-être abîmé ou protégé par un mot de passe.")
        tap("Ouvrir avec…")
        @Suppress("DEPRECATION")
        val view = apps.next().getParcelableExtra<Intent>(Intent.EXTRA_INTENT)!!
        assertEquals(Intent.ACTION_VIEW, view.action)
        assertEquals("application/pdf", view.type)
        assertEquals(CloudStore.uri("$CLOUD:Contrat.pdf"), view.data)

        // Favorites are shown together, no matter where they are.
        hold("Achats")
        tap("Plus d'actions")
        tap("Ajouter aux favoris")
        tapPlace("Favoris")
        waitFor("Achats")
        waitUntilGone("Contrat.pdf")
        screenshot("14-favoris")
        // Pressing shortly opens the folder.
        tap("Achats")
        waitFor("Ce dossier est vide.")
        back()
        waitFor("Achats")

        // All photos, with pictures that were created by Android's code.
        tapTab("Photos")
        waitUntil("photos") {
            js("[...document.querySelectorAll('.photos .picture img')].some(i => i.naturalWidth > 0)") == "true"
        }
        screenshot("15-photos")
        waitFor("Aujourd'hui")
        tap("Mois")
        waitUntilGone("Aujourd'hui")
        tap("Années")
        waitUntil("years") { js("document.querySelectorAll('.year').length") != "0" }
        screenshot("52-photos-annees")
        tap("Jours")
        waitFor("Aujourd'hui")
        tap("Filtrer")
        screenshot("40-photos-menu")
        tap("Sauvegardées")
        js("document.querySelector('dialog .main').click()")
        waitFor("Vacances.jpg")
        screenshot("41-photos-jour")
        tap("Retirer le filtre : Sauvegardées")
        waitUntilGone("Retirer le filtre : Sauvegardées")
        tapPlace(CLOUD)
        waitFor("Contrat.pdf")

        // Copy two files into the encrypted folder.
        hold("Vacances.jpg")
        tap("Notes.txt")
        screenshot("5-selection")
        tap("Copier")
        tapPlace(VAULT)
        waitUntilGone("Achats")
        screenshot("6-coller")
        tap("Coller ici")
        waitFor("Vacances.jpg")
        waitFor("Notes.txt")
        assertEquals(setOf("Notes.txt", "Vacances.jpg"), RcloneRpc.listNames("$VAULT:").toSet())
        assertFalse(cloudDir.walk().filter { it.parentFile != cloudDir }.any { "Notes" in it.name })
        screenshot("7-coffre")

        // Delete one of them again.
        hold("Notes.txt")
        tap("Supprimer")
        screenshot("8-supprimer")
        tap("Supprimer")
        waitUntil("deletion") { RcloneRpc.listNames("$VAULT:") == listOf("Vacances.jpg") }

        // Add a file that was chosen in Android's file picker.
        apps.picked = Intent().setData(CloudStore.uri("$CLOUD:Contrat.pdf"))
        tapTab("Ajouter")
        tap("Ajouter des fichiers")
        waitFor("Contrat.pdf")
        waitUntil("added file") { "Contrat.pdf" in RcloneRpc.listNames("$VAULT:") }

        // The files on the phone, and back again.
        tapPlace(PHONE)
        tap("Download")
        tap("shared-test")
        waitFor("photo.txt")
        screenshot("9-telephone")
        tap("devis.odt")
        val local = apps.next()
        assertEquals(Intent.ACTION_VIEW, local.action)
        assertEquals("devis", appContext.contentResolver.openInputStream(local.data!!)!!.use {
            it.readBytes().decodeToString()
        })
        back()
        waitFor("shared-test")
        back()
        waitFor("Download")

        // Turning the phone must not start again from the beginning.
        instrumentation.uiAutomation.setRotation(UiAutomation.ROTATION_FREEZE_90)
        try {
            waitFor("Download")
            screenshot("10-paysage")
        } finally {
            instrumentation.uiAutomation.setRotation(UiAutomation.ROTATION_FREEZE_0)
            instrumentation.uiAutomation.setRotation(UiAutomation.ROTATION_UNFREEZE)
        }
        waitFor("Download")
    }

    /** A sheet of paper that isn't exactly below the camera. */
    private fun takePhoto(target: Uri) {
        val bitmap = Bitmap.createBitmap(3000, 4000, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        canvas.drawColor(Color.rgb(95, 70, 50))
        canvas.setMatrix(Matrix().apply {
            val sheet = floatArrayOf(0f, 0f, 210f, 0f, 210f, 297f, 0f, 297f)
            val photo = floatArrayOf(520f, 480f, 2500f, 560f, 2760f, 3500f, 260f, 3420f)
            setPolyToPoly(sheet, 0, photo, 0, 4)
        })
        canvas.drawRect(0f, 0f, 210f, 297f, Paint().apply { color = Color.rgb(228, 224, 212) })
        val text = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = Color.rgb(40, 40, 60)
            textSize = 14f
        }
        canvas.drawText("Facture d'électricité", 20f, 35f, text)
        text.textSize = 7f
        for (line in 0 until 20) {
            canvas.drawText("Ligne ${line + 1} : un texte pour essayer le scanner.", 20f, 60f + 10 * line, text)
        }
        appContext.contentResolver.openOutputStream(target, "w")!!.use {
            bitmap.compress(Bitmap.CompressFormat.JPEG, 90, it)
        }
        bitmap.recycle()
    }

    @Test
    fun useScanner() = useOtherApps { apps ->
        val scans = File(appContext.filesDir, "shared/scan")
        fun waitForPicture() = waitUntil("picture") {
            js("""[...document.querySelectorAll('.scan .stage:not(.loading) img')]
                .some(i => i.naturalWidth > 0)""") == "true"
        }

        start()
        waitFor(VAULT)
        tapPlace(VAULT)
        waitFor("Ce dossier est vide.")

        // Closing the camera without a photo does nothing.
        tapTab("Ajouter")
        tap("Scanner un document")
        waitUntil("camera") { apps.cameraStarts == 1 }
        waitUntil("closed") { js("document.querySelector('dialog') == null") == "true" }

        apps.camera = ::takePhoto
        tapTab("Ajouter")
        tap("Scanner un document")
        waitFor("Ajuster les coins")
        waitForPicture()
        waitFor("Faites glisser les coins s'ils ne sont pas sur ceux de la feuille.")
        screenshot("16-coins")
        tap("Continuer")
        waitFor("Scan : 1 page")
        waitForPicture()
        screenshot("17-scan")

        tap("Page")
        waitFor("Ajuster les coins")
        tap("Continuer")
        waitFor("Scan : page 2 sur 2")
        tap("Noir et blanc")
        waitForPicture()
        screenshot("18-pages")

        // Android may end the app before the document is saved.
        assertTrue(scans.exists())
        start()
        waitFor("Scan : page 1 sur 2")
        waitForPicture()

        tap("Enregistrer")
        waitFor("Enregistrer le scan")
        screenshot("19-nom")
        js("document.querySelector('dialog input').value = 'Facture'")
        tap("Enregistrer")
        waitFor("Facture.pdf")
        screenshot("20-pdf")
        waitUntil("document") { RcloneRpc.listNames("$VAULT:") == listOf("Facture.pdf") }
        assertFalse(scans.exists())

        // Android itself is able to show it.
        val file = File(appContext.cacheDir, "facture.pdf")
        try {
            appContext.contentResolver.openInputStream(CloudStore.uri("$VAULT:Facture.pdf"))!!.use {
                file.outputStream().use(it::copyTo)
            }
            PdfRenderer(ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)).use {
                assertEquals(2, it.pageCount)
                it.openPage(0).use { page ->
                    // A4
                    assertEquals(595, page.width)
                    assertEquals(841, page.height)
                    val bitmap = Bitmap.createBitmap(595, 841, Bitmap.Config.ARGB_8888)
                    bitmap.eraseColor(Color.RED)
                    page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                    // The paper is white now.
                    assertEquals(Color.WHITE, bitmap.getPixel(560, 800))
                }
            }
        } finally {
            file.delete()
        }
    }

    private fun createPDF(file: File) {
        val document = PdfDocument()
        try {
            for (number in 1..3) {
                val page = document.startPage(PdfDocument.PageInfo.Builder(595, 842, number).create())
                val text = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = 40f }
                page.canvas.drawText("Page $number du contrat", 60f, 90f, text)
                text.textSize = 14f
                for (line in 1..20) {
                    page.canvas.drawText("Article $line : un texte pour essayer.", 60f, 130f + 22 * line, text)
                }
                document.finishPage(page)
            }
            file.outputStream().use(document::writeTo)
        } finally {
            document.close()
        }
    }

    @Test
    fun usePDF() = useOtherApps { apps ->
        fun waitForPages() = waitUntil("pages") {
            js("""(() => {
                const images = [...document.querySelectorAll('.pdf .sheet img')];
                return images.length > 0 && images.some(i => i.naturalWidth > 0);
            })()""") == "true"
        }
        val density = appContext.resources.displayMetrics.density
        createPDF(File(cloudDir, "Contrat.pdf"))
        apps.picked = Intent().setData(CloudStore.uri("$CLOUD:Contrat.pdf"))

        start()
        waitFor(VAULT)
        tapPlace(VAULT)
        waitFor("Ce dossier est vide.")
        tapTab("Ajouter")
        tap("Ajouter des fichiers")
        waitFor("Contrat.pdf")

        tap("Contrat.pdf")
        waitFor("1 / 3")
        waitForPages()
        screenshot("21-lire-pdf")

        tap("Modifier")
        tap("Page 3")
        tap("Supprimer")
        waitUntilGone("Page 3")
        tap("Page 2")
        tap("Tourner")
        tap("Page 2")
        tap("Page 1")
        tap("Annoter")
        waitFor("Page 1 sur 2")
        waitForPages()
        tap("Texte")
        waitFor("Écrire sur la page")
        js("document.querySelector('dialog textarea').value = 'Lu et approuvé, Évelyne'")
        // The keyboard may still appear.
        waitUntil("red") {
            tap("Rouge")
            js("document.querySelector('dialog [aria-label=Rouge]').ariaPressed") == "\"true\""
        }
        tap("Placer")
        waitFor("Supprimer")
        tap("Surligner")
        touch("Annotations", 40, moves = (0..20).map { 4f * it * density to 0f })
        tap("Signer")
        waitFor("Votre signature")
        touch("Signature", 40, moves = (0..40).map {
            2.5f * it * density to (40 * Math.sin(it / 4.0)).toFloat() * density
        })
        screenshot("22-signature")
        tap("Continuer")
        waitFor("Changer")
        screenshot("23-annoter")
        tap("OK")
        waitFor("1 page choisie")
        waitForPages()
        screenshot("24-pages-pdf")

        tap("Enregistrer")
        waitFor("Enregistrer le PDF")
        screenshot("25-copie")
        tap("Créer une copie")
        waitFor("Contrat modifié.pdf")
        waitUntil("document") {
            RcloneRpc.listNames("$VAULT:").toSet() == setOf("Contrat.pdf", "Contrat modifié.pdf")
        }
        // Nothing that was encrypted may stay behind.
        waitUntil("private copies") {
            File(appContext.filesDir, "shared/pdf").walk().none { it.isFile }
        }

        val file = File(appContext.cacheDir, "contrat.pdf")
        try {
            appContext.contentResolver
                .openInputStream(CloudStore.uri("$VAULT:Contrat modifié.pdf"))!!.use {
                    file.outputStream().use(it::copyTo)
                }
            PdfRenderer(ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)).use {
                assertEquals(2, it.pageCount)
                it.openPage(0).use { page ->
                    val bitmap = Bitmap.createBitmap(595, 842, Bitmap.Config.ARGB_8888)
                    bitmap.eraseColor(Color.WHITE)
                    page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                    // There is only black text, except for the signature.
                    val pixels = IntArray(595 * 842)
                    bitmap.getPixels(pixels, 0, 595, 0, 0, 595, 842)
                    assertTrue(pixels.count { Color.blue(it) > Color.red(it) + 60 } > 50)
                    assertTrue(pixels.count { Color.red(it) > Color.green(it) + 60 && Color.blue(it) < 120 } > 50)
                    // The highlighter.
                    assertTrue(pixels.count { Color.green(it) > Color.blue(it) + 100 } > 200)
                }
                it.openPage(1).use { page -> assertTrue(page.width > page.height) }
            }
        } finally {
            file.delete()
        }

        // Protect it with a password and open it again.
        tap("Contrat modifié.pdf")
        waitFor("1 / 2")
        tap("Modifier")
        tap("Enregistrer")
        tap("Protéger par un mot de passe")
        js("""document.querySelectorAll('dialog input[type=password]')
            .forEach(input => input.value = 'un mot de passe')""")
        js("document.querySelector('dialog:last-of-type input').value = 'Secret'")
        tap("Créer une copie")
        waitFor("Secret.pdf")
        tap("Secret.pdf")
        waitFor("PDF protégé")
        js("document.querySelector('dialog input[type=password]').value = 'un mot de passe'")
        tap("Ouvrir")
        waitFor("1 / 2")
        waitForPages()
        screenshot("26-mot-de-passe")
    }

    @Test
    fun searchContents() {
        fun search(id: String, query: String) = js("""(() => {
            const input = document.querySelector("$id");
            input.value = ${JSONObject.quote(query)};
            input.dispatchEvent(new Event("input"));
        })()""")
        File(cloudDir, "Papiers").mkdirs()
        createPDF(File(cloudDir, "Papiers/Dossier 12.pdf"))
        File(cloudDir, "Papiers/Notes.txt").writeText("Appeler l’électricien lundi")
        File(cloudDir, "Autre.txt").writeText("Une facture d’électricien")

        start()
        waitFor(VAULT)
        tapTab("Paramètres")
        tapSetting("Fichiers et recherche")
        waitFor("Chercher dans le contenu")
        js("showContents()")
        tap("Ajouter un dossier")
        waitFor("Quel dossier lire ?")
        tap(CLOUD)
        tap("Papiers")
        waitFor("$CLOUD / Papiers")
        tap("Lire ce dossier")
        waitFor("2 documents peuvent être trouvés par leur contenu.")
        screenshot("31-contenu")
        tap("Fermer")
        // First to all settings.
        back()
        back()

        tap("Rechercher")
        search("#query", "ELECTRICIEN")
        waitFor("Dans le contenu")
        waitFor("Notes.txt")
        assertNull(locate("Autre.txt"))
        search("#query", "article 7")
        waitFor("Dossier 12.pdf")
        waitUntilGone("Notes.txt")
        screenshot("32-recherche")

        // The document is opened where the words are.
        tap("Dossier 12.pdf")
        waitFor("1 / 3")
        waitUntil("matches") {
            js("document.querySelectorAll('.pdf .found rect').length") == "3"
        }
        tap("Résultat suivant")
        waitUntil("second match") {
            js("document.querySelector('.searchbar .count').textContent") == "\"2 / 3\""
        }
        screenshot("33-chercher-pdf")
        search(".searchbar input", "introuvable")
        waitUntil("no match") {
            js("document.querySelector('.searchbar .count').textContent") == "\"0\""
        }
        back()
        waitFor("Modifier")
        back()
        waitFor("Dossier 12.pdf")

        // The texts are gone together with the folder.
        val texts = File(appContext.filesDir, "shared/contenu")
        fun countTexts() = texts.walk().count { it.isFile && it.name != "liste.bin" }
        assertEquals(2, countTexts())
        js("showContents()")
        tap("Retirer")
        waitUntil("deleted texts") { countTexts() == 0 }
    }

    /** Android decides when jobs run, so this doesn't wait for it. */
    private fun runJob(id: Int) = shell("cmd jobscheduler run -f ${appContext.packageName} $id")

    @Test
    fun backUpPhotos() {
        val camera = File(PhoneAccess.phoneRoot, "DCIM/shared-test")
        camera.deleteRecursively()
        assertTrue(camera.mkdirs())
        val jobs = appContext.getSystemService(JobScheduler::class.java)
        fun takePhoto(name: String) = File(camera, name).let {
            createImage(it)
            // Newer files may not be complete yet.
            it.setLastModified(System.currentTimeMillis() - 60_000)
        }
        fun copies() = RcloneRpc.listNames("$VAULT:").flatMap { RcloneRpc.listNames("$VAULT:$it") }

        try {
            takePhoto("shared-1.jpg")
            start()
            waitFor(VAULT)
            tapTab("Paramètres")
            tapSetting("Photos")
            tap("Sauvegarde des photos")
            waitFor("$PHONE / DCIM (appareil photo)")
            screenshot("34-sauvegarde")
            tap("Choisir un dossier")
            tap(VAULT)
            tap("Copier ici")
            waitFor("Changer")
            tap("Activer")
            waitUntil("first copy") { "shared-1.jpg" in copies() }
            waitUntil("status") { pageText()?.contains("À jour") == true }
            screenshot("35-sauvegarde")
            // The name must not be visible in the cloud.
            assertFalse(cloudDir.walk().any { it.name.contains("shared-1") })

            // This is what happens while the app is closed.
            waitUntil("jobs") { jobs.getPendingJob(2) != null && jobs.getPendingJob(3) != null }
            assertTrue(jobs.getPendingJob(2)!!.isPersisted)
            assertEquals(2, jobs.getPendingJob(3)!!.triggerContentUris!!.size)
            takePhoto("shared-2.jpg")
            runJob(2)
            waitUntil("second copy") { "shared-2.jpg" in copies() }
            takePhoto("shared-3.jpg")
            File(camera, "shared-3.jpg").let {
                val modified = it.lastModified()
                ExifInterface(it).apply {
                    setAttribute(ExifInterface.TAG_DATETIME_ORIGINAL, "2019:05:04 10:20:30")
                    saveAttributes()
                }
                it.setLastModified(modified)
            }
            runJob(3)
            waitUntil("third copy") { "shared-3.jpg" in copies() }
            // It has to wait for the next photo.
            waitUntil("next job") { jobs.getPendingJob(3) != null }

            tap("Désactiver")
            waitUntil("disabled") {
                jobs.getPendingJob(2) == null && jobs.getPendingJob(3) == null
            }
            assertTrue(File(camera, "shared-1.jpg").exists())

            // Delete one photo here and in the encrypted folder, and another one only here.
            tapTab("Photos")
            hold("shared-1.jpg")
            tap("Supprimer")
            waitFor("La copie reste dans $VAULT.")
            screenshot("42-supprimer-partout")
            js("document.querySelectorAll('dialog input[type=radio]')[1].click()")
            tap("Supprimer")
            waitUntil("deleted everywhere") {
                !File(camera, "shared-1.jpg").exists() && "shared-1.jpg" !in copies()
            }
            waitUntil("closed") { js("document.querySelector('dialog') == null") == "true" }
            hold("shared-2.jpg")
            tap("Supprimer")
            waitFor("La copie reste dans $VAULT.")
            tap("Supprimer")
            waitUntil("deleted here") { !File(camera, "shared-2.jpg").exists() }
            assertEquals(setOf("shared-2.jpg", "shared-3.jpg"), copies().toSet())
            assertTrue(File(camera, "shared-3.jpg").exists())

            // The camera knows better than the file when this was taken.
            tap("Mois")
            waitUntil("date") { pageText()?.contains("mai 2019", ignoreCase = true) == true }
            screenshot("43-date")
            tap("shared-3.jpg")
            waitUntil("photo") {
                js("[...document.querySelectorAll('.stage img')].some(i => i.naturalWidth > 0)") == "true"
            }
            // The next photo follows the finger.
            fun shownPhoto() = JSONArray("[${js("document.querySelector('dialog h1 span').textContent")}]")
                .getString(0)
            fun isVisible() = js("""
                [...document.querySelectorAll('.slide')].some(e => !e.inert
                    && Math.abs(e.getBoundingClientRect().left) < 1 && e.querySelector('img'))
            """) == "true"
            touch("shared-3.jpg", 40, moves = (1..8).map { it * 50f to 0f })
            waitUntil("other photo") { shownPhoto() != "shared-3.jpg" && isVisible() }
            screenshot("51-glisser")
            touch(shownPhoto(), 40, moves = (1..8).map { it * -50f to 0f })
            waitUntil("same photo") { shownPhoto() == "shared-3.jpg" && isVisible() }
            tap("Favori")
            waitUntil("favorite") { js("!!document.querySelector('footer .marked')") == "true" }
            screenshot("44-photo-ouverte")
            tap("Favori")
            waitUntil("no favorite") { js("!!document.querySelector('footer .marked')") == "false" }
            tap("Album")
            waitFor("Nouvel album")
            js("document.querySelector('dialog input').value = 'Plage'")
            tap("Créer")
            waitUntil("album") { js("albums.length") == "1" }
            back()
            js("showAlbums()")
            waitFor("1 photo")
            screenshot("45-albums")
            tap("Plage")
            waitFor("Supprimer l'album")
            js("attempt(async () => setAlbums(await call('albums.delete', { id: albums[0].id })))")
            waitUntilGone("Supprimer l'album")

            // The other one is still in the trash.
            tapTab("Paramètres")
            tapSetting("Libérer de la place")
            tap("Corbeille")
            waitFor("Encore 30 jours")
            screenshot("46-corbeille")
            tap("shared-2.jpg")
            tap("Restaurer")
            waitUntil("restored") { File(camera, "shared-2.jpg").exists() }
            // The next one is shown, and it is still in the trash.
            waitUntil("next photo") {
                js("document.querySelector('dialog h1').textContent")?.contains("shared-1.jpg") == true
            }
            back()
            waitUntilGone("shared-2.jpg")
            waitFor("shared-1.jpg")

            // Only the copies are left after this.
            tapTab("Photos")
            waitFor("shared-2.jpg")
            js("freeSpace()")
            tap("Toutes")
            waitUntil("photos to delete") {
                js("document.querySelector('dialog .freed')?.textContent")?.contains("2 photos") == true
            }
            screenshot("47-liberer")
            tap("Libérer")
            waitFor("2 photos ne sont plus sur ce téléphone.")
            screenshot("48-libere")
            assertEquals(emptyList<String>(), camera.list()!!.toList())
            assertEquals(setOf("shared-2.jpg", "shared-3.jpg"), copies().toSet())
            tap("Fermer")
            waitFor("shared-3.jpg")
        } finally {
            SharedCore.current?.app?.call("backup.set", """{"enabled": false}""")
            camera.deleteRecursively()
        }
    }

    /** A video whose index is at the end, far away from the pictures, like the ones of cameras. */
    private fun createVideo(file: File) {
        val data = instrumentation.context.assets.open("film.mp4").use { it.readBytes() }
        val index = (0..data.size - 4).last {
            String(data, it, 4, Charsets.ISO_8859_1) == "moov"
        } - 4
        val space = 3 shl 20
        file.outputStream().use {
            it.write(data, 0, index)
            it.write(java.nio.ByteBuffer.allocate(8).putInt(space).put("free".toByteArray()).array())
            it.write(ByteArray(space - 8))
            it.write(data, index, data.size - index)
        }
    }

    /** Two fingers in the middle of the screen. The distances are parts of its width. */
    private fun pinch(from: Float, to: Float) {
        val webView = webView()!!
        val location = IntArray(2)
        onMain { webView.getLocationOnScreen(location) }
        val x = location[0] + webView.width / 2f
        val y = location[1] + webView.height / 2f
        val properties = Array(2) {
            MotionEvent.PointerProperties().apply {
                id = it
                toolType = MotionEvent.TOOL_TYPE_FINGER
            }
        }
        val start = SystemClock.uptimeMillis()
        fun send(action: Int, count: Int, distance: Float) {
            val positions = Array(2) {
                MotionEvent.PointerCoords().apply {
                    this.x = x + webView.width * distance / 2 * (if (it == 0) -1 else 1)
                    this.y = y
                    pressure = 1f
                    size = 1f
                }
            }
            val event = MotionEvent.obtain(start, SystemClock.uptimeMillis(), action, count,
                properties, positions, 0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0)
            assertTrue(instrumentation.uiAutomation.injectInputEvent(event, true))
            event.recycle()
            Thread.sleep(30)
        }

        val second = 1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT
        send(MotionEvent.ACTION_DOWN, 1, from)
        send(MotionEvent.ACTION_POINTER_DOWN or second, 2, from)
        for (i in 1..10) {
            send(MotionEvent.ACTION_MOVE, 2, from + (to - from) * i / 10)
        }
        send(MotionEvent.ACTION_POINTER_UP or second, 2, to)
        send(MotionEvent.ACTION_UP, 1, to)
        Thread.sleep(500)
    }

    @Test
    fun playAndEdit() {
        val camera = File(PhoneAccess.phoneRoot, "DCIM/shared-test")
        camera.deleteRecursively()
        assertTrue(camera.mkdirs())
        fun number(script: String) = js(script)?.toDoubleOrNull() ?: -1.0
        fun play(from: String) {
            waitUntil("$from: playing") {
                number("document.querySelector('.slide video')?.currentTime") > 0.5
            }
            // Only the end and the beginning were needed until now.
            js("document.querySelector('.slide video').currentTime = 6")
            waitUntil("$from: moved") {
                number("document.querySelector('.slide video')?.currentTime") > 6.3
            }
            waitUntil("$from: end") { js("!document.querySelector('.slide video')") == "true" }
        }

        try {
            val video = File(camera, "shared-film.mp4")
            createVideo(video)
            val photo = File(camera, "shared-photo.jpg")
            createImage(photo)
            val original = photo.readBytes()
            val old = File(camera, "shared-souvenir.jpg")
            createImage(old)
            val lastYear = Calendar.getInstance().apply { add(Calendar.YEAR, -1) }
            assertTrue(old.setLastModified(lastYear.timeInMillis))
            // This one is not from the camera.
            createImage(File(phoneDir, "shared-recue.jpg"))

            start()
            waitFor(VAULT)
            tapTab("Photos")
            waitFor("Il y a 1 an")
            screenshot("52-souvenirs")
            tap("Masquer les souvenirs")
            waitUntilGone("Il y a 1 an")

            fun isShown(name: String) = js("shown.some(item => item.name === '$name')") == "true"
            waitUntil("camera") { isShown("shared-photo.jpg") }
            assertFalse(isShown("shared-recue.jpg"))
            tap("Autres dossiers")
            waitFor("shared-test")
            waitUntil("cover") {
                js("[...document.querySelectorAll('.photo-folder img')].some(i => i.naturalWidth > 0)") == "true"
            }
            screenshot("63-autres-dossiers")
            tap("shared-test")
            waitFor("shared-recue.jpg")
            tap("Montrer aussi dans Mes photos")
            waitUntil("added folder") { js("home.prefs.photoFolders?.length") == "1" }
            screenshot("64-dossier")
            // The messages would be above the folders.
            js("document.getElementById('toasts').replaceChildren()")
            back()
            waitFor("Aussi dans Mes photos")
            tap("shared-test")
            waitFor("shared-recue.jpg")
            back()
            waitFor("Aussi dans Mes photos")
            back()
            waitUntil("both") { isShown("shared-recue.jpg") && isShown("shared-photo.jpg") }
            // What is shown can also be chosen for everything at once.
            tap("Autres dossiers")
            tap("Choisir les dossiers")
            waitFor("Dossiers de Mes photos")
            // There are two of them with the same name.
            waitFor("Download / shared-test")
            screenshot("67-choix-des-dossiers")
            tap("Download / shared-test")
            waitUntil("not chosen anymore") {
                js("addedFolders().length === 0 && hiddenFolders().length === 0") == "true"
            }
            tap("Terminer")
            waitUntil("only the camera") { !isShown("shared-recue.jpg") }

            tap("shared-film.mp4")
            waitUntil("video") { number("document.querySelector('.slide video')?.videoWidth") == 320.0 }
            screenshot("53-video")
            play("phone")
            back()

            tap("shared-photo.jpg")
            tap("Modifier")
            waitFor("Carré")
            tap("À droite")
            screenshot("54-modifier")
            tap("Enregistrer")
            val edited = File(camera, "shared-photo (modifiée).jpg")
            waitUntil("edited photo") { edited.exists() }
            waitFor("shared-photo (modifiée).jpg")
            screenshot("55-modifiee")
            val size = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            BitmapFactory.decodeFile(edited.path, size)
            assertEquals(800 to 1200, size.outWidth to size.outHeight)
            assertTrue(original.contentEquals(photo.readBytes()))
            back()

            // The same from an encrypted folder. There is no readable copy on the phone.
            js("attempt(() => call('transfer', { sources: [${JSONObject.quote(video.path)}], "
                + "target: ${JSONObject.quote("$VAULT:")}, conflict: 'both' }))")
            waitUntil("encrypted video") { "shared-film.mp4" in RcloneRpc.listNames("$VAULT:") }
            tapPlace(VAULT)
            waitFor("shared-film.mp4")
            tap("shared-film.mp4")
            play("encrypted")
            back()

            tapTab("Paramètres")
            tapSetting("Dossiers chiffrés")
            waitFor("Vérifier mes clés")
            js("checkKeys(${JSONObject.quote(VAULT)})")
            waitFor("Mot de passe 1")
            js("document.querySelectorAll('dialog input[type=password]').forEach("
                + "(input, i) => input.value = ['password2', 'password'][i])")
            tap("Vérifier")
            waitUntil("wrong keys") { pageText()?.contains("Vous les avez inversés") == true }
            js("document.querySelectorAll('dialog input[type=password]').forEach("
                + "(input, i) => input.value = ['password', 'password2'][i])")
            tap("Vérifier")
            waitFor("C'est bon")
            screenshot("56-cles")
            tap("Terminé")

            tapTab("Photos")
            waitFor("shared-souvenir.jpg")
            js("""
                window.touchLog = [];
                for (const type of ["touchstart", "touchmove", "touchend", "touchcancel"]) {
                    document.addEventListener(type, event => touchLog.push([type,
                        event.cancelable, visualViewport.scale, photoView().period,
                        ...[...event.touches].map(touch => Math.round(touch.clientX))].join(" ")),
                        { capture: true, passive: true });
                }
            """)
            fun period() = js("photoView().period")
            fun pinchUntil(from: Float, to: Float, wanted: String) {
                js("touchLog = []")
                pinch(from, to)
                repeat(25) {
                    if (period() == "\"$wanted\"") {
                        return
                    }
                    Thread.sleep(200)
                }
                throw AssertionError("${period()} instead of $wanted: ${js("touchLog.join(', ')")}")
            }
            pinchUntil(.7f, .5f, "month")
            screenshot("57-pincer")
            pinchUntil(.7f, .5f, "year")
            pinchUntil(.25f, .36f, "month")
            pinchUntil(.25f, .36f, "day")
            // The whole page must not become larger.
            assertEquals("1", js("visualViewport.scale"))
            assertEquals("0", js("selection.size"))
        } finally {
            js("savePrefs({ memories: true, checkedKeys: {}, photos: {}, photoFolders: [] })")
            camera.deleteRecursively()
        }
    }

    /** What Google creates, with the dates in separate files. */
    private fun createTakeout(file: File) {
        val photo = File(cloudDir, "shared-google.jpg")
        createImage(photo)
        val video = File(cloudDir, "shared-google.mp4")
        createVideo(video)
        val year = "Takeout/Google Photos/Photos de 2019"
        ZipOutputStream(file.outputStream()).use { zip ->
            fun add(name: String, data: ByteArray) {
                zip.putNextEntry(ZipEntry(name))
                zip.write(data)
                zip.closeEntry()
            }
            fun details(seconds: Long) =
                """{"photoTakenTime":{"timestamp":"$seconds"}}""".toByteArray()
            add("$year/PXL_0001.jpg", photo.readBytes())
            add("$year/PXL_0001.jpg.supplemental-metadata.json", details(1_557_000_000))
            add("$year/PXL_0002.mp4", video.readBytes())
            add("$year/PXL_0002.mp4.supplemental-metadata.json", details(1_560_000_000))
            add("Takeout/Google Photos/Vacances partagées/PXL_0001.jpg", photo.readBytes())
        }
        assertTrue(photo.delete())
        assertTrue(video.delete())
    }

    @Test
    fun importGooglePhotos() {
        createTakeout(File(phoneDir, "takeout-20270101T000000Z-001.zip"))
        fun value(script: String): String? {
            js("window.testValue = null; (async () => $script)()"
                + ".catch(error => error.message).then(value => testValue = value)")
            waitUntil(script) { js("testValue") != null }
            return js("testValue")
        }

        try {
            start()
            waitFor(VAULT)
            tapTab("Paramètres")
            tapSetting("Photos")
            tap("Importer Google Photos")
            waitFor("Ouvrir Google Takeout")
            screenshot("58-google")
            tap("Choisir le dossier")
            tap(PHONE)
            tap("Download")
            tap("shared-test")
            tap("Choisir ce dossier")
            waitFor("Recréer aussi les albums (1)")
            tap("Choisir un dossier")
            tap(VAULT)
            tap("Copier ici")
            waitFor("Importer")
            screenshot("59-google")
            tap("Importer")
            waitFor("Importation terminée")
            screenshot("60-google")
            assertEquals(listOf("PXL_0001.jpg"), RcloneRpc.listNames("$VAULT:2019-05"))
            assertEquals(listOf("PXL_0002.mp4"), RcloneRpc.listNames("$VAULT:2019-06"))
            assertFalse(cloudDir.walk().any { it.name.contains("PXL") })
            tap("Fermer")

            tapTab("Photos")
            waitUntil("imported photos") {
                js("shown.filter(item => item.name.startsWith('PXL_')).length") == "2"
            }
            // They are old, so they are far below the other ones.
            js("showTile(shown.findIndex(item => item.name === 'PXL_0001.jpg'))")
            waitFor("PXL_0001.jpg")
            screenshot("61-importees")
            assertEquals("\"Vacances partagées 1\"",
                value("(await call('albums')).map(a => a.name + ' ' + a.items.length).join()"))

            // The small pictures don't need the cloud anymore.
            js("window.testPhotos = shown.filter(item => item.name.startsWith('PXL_'))")
            assertEquals("2", js("testPhotos.length"))
            val folder = File(cloudDir, "Coffre")
            val hidden = File(cloudDir, "Ailleurs")
            assertTrue(folder.renameTo(hidden))
            // The video comes first and is smaller than that.
            assertEquals("\"320 384\"", value("""
                (await Promise.all(testPhotos.map(async item => {
                    const image = new Image();
                    image.src = pictureURL("/photo", item) + "&again=1";
                    await image.decode();
                    return Math.min(384, Math.max(image.naturalWidth, image.naturalHeight));
                }))).join(" ")
            """.trim()))
            assertTrue(hidden.renameTo(folder))

            tapTab("Paramètres")
            tapSetting("Photos")
            tap("Miniatures")
            waitFor("Place maximale")
            screenshot("62-miniatures")
            tap("Tout effacer")
            waitUntil("no thumbnails") { js("thumbsStatus.count") == "0" }
            tap("Fermer")
        } finally {
            js("""(async () => {
                await call("google.end");
                for (const { id } of await call("albums")) {
                    await call("albums.delete", { id });
                }
            })()""")
            Thread.sleep(500)
        }
    }

    @Test
    fun findLargeFiles() {
        val data = ByteArray(11_000_000).also { java.util.Random(1).nextBytes(it) }
        File(phoneDir, "film.bin").writeBytes(data)
        File(phoneDir, "film (1).bin").writeBytes(data)
        File(cloudDir, "film.bin").writeBytes(data)
        start()
        waitFor(VAULT)
        js("go({ page: 'large' })")
        waitFor("film (1).bin")
        screenshot("49-gros-fichiers")
        tap("Doublons")
        tap("Choisir les copies en trop")
        screenshot("50-doublons")
        tap("Supprimer")
        js("document.querySelector('dialog input[type=checkbox]').click()")
        tap("Supprimer")
        waitUntil("deleted") { !File(phoneDir, "film (1).bin").exists() }
        assertTrue(File(phoneDir, "film.bin").exists())
        assertTrue(File(cloudDir, "film.bin").exists())
        waitFor("Aucun doublon trouvé.")
    }

    @Test
    fun receiveFiles() {
        val contentUri = CloudStore.uri("$CLOUD:Reçu.txt")
        File(cloudDir, "Reçu.txt").writeText("reçu")
        fun share(intent: Intent) {
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            val activities = appContext.packageManager.queryIntentActivities(intent, 0)
            val own = activities.single { it.activityInfo.packageName == appContext.packageName }
            appContext.startActivity(
                intent.setClassName(appContext.packageName, own.activityInfo.name))
        }

        // The app doesn't have to be open.
        share(Intent(Intent.ACTION_SEND).setType("text/plain")
            .putExtra(Intent.EXTRA_STREAM, contentUri))
        waitFor("Où enregistrer « Reçu.txt » ?")
        screenshot("36-recevoir")
        tap(VAULT)
        tap("Enregistrer ici")
        waitUntil("file") { RcloneRpc.listNames("$VAULT:") == listOf("Reçu.txt") }
        waitFor("Reçu.txt")

        // The last folder is suggested.
        share(Intent(Intent.ACTION_SEND).setType("text/plain")
            .putExtra(Intent.EXTRA_SUBJECT, "Un article")
            .putExtra(Intent.EXTRA_TEXT, "https://example.org/"))
        waitFor("Où enregistrer ce texte ?")
        tap("Enregistrer ici")
        waitFor("Un article.txt")
        screenshot("37-recu")

        share(Intent(Intent.ACTION_SEND_MULTIPLE).setType("*/*")
            .putParcelableArrayListExtra(Intent.EXTRA_STREAM, arrayListOf(contentUri, contentUri)))
        waitFor("Où enregistrer ces 2 fichiers ?")
        // To the list of all places first.
        back()
        waitFor(PHONE)
        back()
        waitUntil("closed") { js("document.querySelector('dialog[open]')?.tagName ?? null") == null }
    }

    @Test
    fun readOffline() = useOtherApps { apps ->
        val names = listOf("Devis.odt", "Notes.txt", "Vacances.jpg")
        createImage(File(phoneDir, "Vacances.jpg"))
        File(phoneDir, "Devis.odt").writeText("devis")
        File(phoneDir, "Notes.txt").writeText("Sans connexion")
        // rclone remembers where an alias has led to, so the other remote can't be disconnected.
        SharedCore.get(appContext).app.call("transfer", JSONObject()
            .put("sources", JSONArray(names.map { File(phoneDir, it).toString() }))
            .put("target", "$VAULT:")
            .put("move", false)
            .put("conflict", "both")
            .toString())
        waitUntil("files") { RcloneRpc.listNames("$VAULT:").sorted() == names }

        start()
        waitFor(VAULT)
        tapPlace(VAULT)
        waitUntilGone("Android")
        for (name in names.reversed()) {
            if (name == "Vacances.jpg") hold(name) else tap(name)
        }
        tap("Plus d'actions")
        tap("Garder hors connexion")
        tapPlace("Hors connexion")
        waitUntil("downloads") { pageText()?.contains("3 éléments · ") == true &&
            pageText()?.contains("à jour") == true }
        screenshot("38-hors-connexion")
        val copies = File(appContext.filesDir, "shared/horsligne")
        assertEquals(4, copies.listFiles()!!.size)
        assertTrue(copies.walk().none { it.isFile && it.readText().contains("Sans connexion") })

        // The cloud can't be reached anymore.
        RcloneRpc.deleteRemote(VAULT)
        RcloneRpc.createRemote(VAULT, "webdav", mapOf("url" to "http://127.0.0.1:9/"))
        tap("Notes.txt")
        waitUntil("text") { pageText()?.contains("Sans connexion") == true }
        back()
        tap("Vacances.jpg")
        waitUntil("photo") {
            js("[...document.querySelectorAll('.stage img')].some(i => i.naturalWidth > 0)") == "true"
        }
        back()
        tap("Devis.odt")
        val intent = apps.next()
        assertEquals("${BuildConfig.APPLICATION_ID}.opened", intent.data!!.authority)
        assertEquals(0, intent.flags and Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
        appContext.contentResolver.openInputStream(intent.data!!)!!.use {
            assertEquals("devis", it.readBytes().decodeToString())
        }

        tapPlace(VAULT)
        tap("Affichage")
        tap("Actualiser")
        waitUntil("message") {
            pageText()?.contains("les fichiers gardés hors connexion sont affichés.") == true
        }
        waitFor("Devis.odt")
        screenshot("39-sans-internet")

        SharedCore.current!!.app.call(
            "offline.set",
            """{"add": false, "items": [{"id": "$VAULT:Vacances.jpg"},
                {"id": "$VAULT:Devis.odt"}, {"id": "$VAULT:Notes.txt"}]}""",
        )
        assertFalse(copies.exists())
    }

    @Test
    fun useSettings() {
        start()
        tapTab("Paramètres")
        waitFor("Ajouter un cloud")
        screenshot("11-parametres")
        tapSetting("Ce téléphone")
        waitFor("Sécurité et réglages")
        screenshot("68-ce-telephone")

        // Secrets must not be in screenshots.
        fun isSecure() = onMain {
            activity()!!.window.attributes.flags and WindowManager.LayoutParams.FLAG_SECURE != 0
        }
        assertFalse(isSecure())
        SharedCore.get(appContext).hideFromScreenshots(true)
        waitUntil("secure") { isSecure() }
        SharedCore.get(appContext).hideFromScreenshots(false)
        waitUntil("not secure") { !isSecure() }

        js("call('device.settings')")
        val header = appContext.createConfigurationContext(
            Configuration(appContext.resources.configuration).apply { setLocale(Locale.FRENCH) },
        ).getString(R.string.pref_header_permissions)
        waitUntil("settings") { header in nativeTexts() }
        screenshot("12-reglages")

        // Use the other interface and go back.
        val prefs = Preferences(appContext)
        prefs.classicFiles = true
        back()
        waitUntil("old interface") { onMain { activity() != null && findWebView() == null } }
        prefs.classicFiles = false
        start()
        waitFor("Paramètres")
    }

    /** A folder that only the shared code knows, next to another encrypted one. */
    @Test
    fun deleteCommonFolder() {
        val remote = "Albums-$CLOUD"
        val folder = File(cloudDir, "MesDrives - Albums")
        RcloneRpc.createRemote(remote, "crypt", mapOf(
            "remote" to "$CLOUD:${folder.name}",
            "password" to "password",
            "password2" to "password2",
            "rsaf:group" to "essai",
            RcloneRpc.CUSTOM_OPT_GROUP_ROLE to RcloneRpc.COMMON_MAIN,
            "rsaf:group_name" to "Albums",
        ))
        try {
            RcloneRpc.mkdir("$remote:${CommonFolder.FILES}/Vacances")
            File(cloudDir, "Gardé.txt").writeText("x")

            start()
            waitFor("Vacances")
            tap("Détails")
            waitFor("Choisir les clouds")
            screenshot("65-dossier-commun")
            tap("Supprimer…")
            tap("Supprimer dans tous les clouds")
            tap("Je comprends que ces fichiers seront supprimés de tous ces clouds.")
            screenshot("66-supprimer-partout")
            assertTrue(folder.exists())
            tap("Tout supprimer")
            waitFor("Dossier supprimé")
            assertFalse(folder.exists())
            assertFalse(remote in RcloneRpc.remoteNames)
            assertTrue(File(cloudDir, "Gardé.txt").exists())
            assertTrue(File(cloudDir, "Coffre").exists())
            tap("Fermer")
            waitFor("Gardé.txt")
        } finally {
            if (remote in RcloneRpc.remoteNames) {
                RcloneRpc.deleteRemote(remote)
            }
        }
    }

    @Test
    fun useCommonFolder() = useOtherApps { apps ->
        // This chooses another name if there is already one.
        val remote = CommonFolder.remoteName(CLOUD)
        RcloneRpc.createRemote(
            remote,
            CommonFolder.type(CLOUD),
            CommonFolder.options(CLOUD, true, "password", "password2"),
        )
        val files = "$remote:${CommonFolder.FILES}"
        RcloneRpc.mkdir(files)
        createImage(File(phoneDir, "Vacances.jpg"))

        // It's the start page.
        start()
        waitUntil("common folder") {
            js("document.querySelector('.place[aria-current]').textContent.trim()") == "\"Commun\""
        }
        val core = SharedCore.get(appContext)
        core.app.call("transfer", JSONObject()
            .put("sources", JSONArray(listOf(File(phoneDir, "Vacances.jpg").toString())))
            .put("target", files)
            .put("conflict", "both")
            .toString())
        waitFor("Vacances.jpg")
        assertEquals(listOf("Vacances.jpg"), RcloneRpc.listNames(files))
        assertFalse(cloudDir.walk().any { "Vacances" in it.name })
        // Changing something also starts the service that updates the copies.
        waitUntil("up to date") {
            !Preferences(appContext).commonDirty && core.commonTimes[CLOUD] != null
        }
        screenshot("13-commun")

        // Albums and favorites are in there, too.
        fun call(method: String, args: JSONObject = JSONObject()) =
            JSONObject(core.app.call(method, args.toString())).also {
                assertEquals("", it.optString("error"))
            }
        call("favorites.set", JSONObject().put("add", true).put("items",
            JSONArray().put(JSONObject().put("id", "$files/Vacances.jpg"))))
        tapTab("Paramètres")
        tapSetting("Dossiers chiffrés")
        tap("Albums et favoris")
        waitUntil("details") { js("!!document.querySelector('dialog [role=status]')") == "true" }
        tap("Mettre à jour")
        waitUntil("albums and favorites") { "Réglages" in RcloneRpc.listNames("$remote:") }
        waitUntil("success") { "Dernière mise à jour" in pageText().orEmpty() }
        screenshot("69-albums-et-favoris")
        assertEquals(listOf("albums.json.gz"), RcloneRpc.listNames("$remote:Réglages"))
        assertFalse(cloudDir.walk().any { "albums" in it.name })
        tap("Fermer")
        call("favorites.set", JSONObject().put("add", false).put("items",
            JSONArray().put(JSONObject().put("id", "$files/Vacances.jpg"))))

        // Links are sent as text.
        call("device.shareText", JSONObject().put("text", "https://example.com/a"))
        @Suppress("DEPRECATION")
        val sent = apps.next().getParcelableExtra<Intent>(Intent.EXTRA_INTENT)!!
        assertEquals("text/plain", sent.type)
        assertEquals("https://example.com/a", sent.getStringExtra(Intent.EXTRA_TEXT))

        // Both interfaces must know when the copies were updated.
        val times = core.commonTimes
        val prefs = Preferences(appContext)
        prefs.classicFiles = true
        CommonSync.claim(appContext)
        assertEquals(times, prefs.commonTimes)
        prefs.setCommonLastSuccess(CLOUD, 5)
        prefs.classicFiles = false
        CommonSync.claim(appContext)
        assertEquals(mapOf(CLOUD to 5L), core.commonTimes)

        // Another part of the app opens a cloud.
        appContext.startActivity(FilesActivity.createIntent(appContext, CLOUD)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        waitUntil("cloud") {
            js("document.querySelector('.place[aria-current]').textContent.trim()") == "\"$CLOUD\""
        }
    }

    @Test
    fun filesWithoutPath() {
        // The app does not need any permissions for its own files.
        val treeUri = DocumentsContract.buildTreeDocumentUri(
            BuildConfig.DOCUMENTS_AUTHORITY, "$CLOUD:")
        val folder = FileItem(DocumentStore.rootUri(treeUri), "Mes dossiers", true)
        var allowed = listOf(folder)
        val documents = SharedDocuments(appContext) { allowed }
        val root = documents.folderId(folder)
        assertTrue(root.startsWith("//") && root.endsWith("/Mes dossiers"))

        fun names(id: String): List<String> = JSONArray(documents.list(id)).let { items ->
            (0 until items.length()).map { items.getJSONObject(it).getString("name") }.sorted()
        }
        fun write(id: String, text: String) =
            ParcelFileDescriptor.AutoCloseOutputStream(
                ParcelFileDescriptor.adoptFd(documents.create(id).toInt()),
            ).use { it.write(text.toByteArray()) }
        fun read(id: String) =
            ParcelFileDescriptor.AutoCloseInputStream(
                ParcelFileDescriptor.adoptFd(documents.openRead(id).toInt()),
            ).use { it.readBytes().decodeToString() }

        File(cloudDir, "Projets/2026").mkdirs()
        File(cloudDir, "Projets/2026/idées.txt").writeText("idées")
        val dir = "$root/Projets/2026"
        // Without listing the parents first.
        assertEquals("idées", read("$dir/idées.txt"))
        val stat = JSONObject(documents.stat("$dir/idées.txt"))
        assertEquals("$dir/idées.txt", stat.getString("id"))
        assertEquals(6L, stat.getLong("size"))
        assertFalse(stat.getBoolean("dir"))
        assertTrue(JSONObject(documents.stat(dir)).getBoolean("dir"))

        documents.createDir("$dir/Été")
        write("$dir/Été/a.txt", "contenu")
        waitUntil("written") { read("$dir/Été/a.txt") == "contenu" }
        assertEquals(listOf("idées.txt", "Été"), names(dir))

        // An existing file must never be replaced or get a copy with another name.
        assertThrows(Exception::class.java) { documents.create("$dir/idées.txt") }
        assertThrows(Exception::class.java) { documents.createDir("$dir/Été") }
        assertEquals(listOf("idées.txt", "Été"), names(dir))
        assertEquals("idées", read("$dir/idées.txt"))

        documents.rename("$dir/Été", "Hiver")
        assertEquals("contenu", read("$dir/Hiver/a.txt"))
        assertThrows(Exception::class.java) { documents.stat("$dir/Été/a.txt") }
        assertThrows(Exception::class.java) { documents.rename("$dir/Hiver", "idées.txt") }
        documents.delete("$dir/Hiver")
        assertEquals(listOf("idées.txt"), names(dir))

        // Files that were chosen separately.
        val picked = documents.addPicked(CloudStore.uri("$CLOUD:Projets/2026/idées.txt"))
        assertEquals("idées", read(picked))
        assertEquals("idées.txt", JSONObject(documents.stat(picked)).getString("name"))
        documents.releasePicked()
        assertThrows(Exception::class.java) { documents.stat(picked) }

        // The user can change their mind.
        allowed = emptyList()
        assertThrows(Exception::class.java) { SharedDocuments(appContext) { allowed }.list(root) }
    }
}
