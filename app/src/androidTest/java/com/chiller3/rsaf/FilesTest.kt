/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.accessibilityservice.AccessibilityService
import android.app.LocaleManager
import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.os.LocaleList
import android.os.ParcelFileDescriptor
import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.chiller3.rsaf.files.CloudStore
import com.chiller3.rsaf.files.Conflict
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.FileStore
import com.chiller3.rsaf.files.FileTransfer
import com.chiller3.rsaf.files.FilesActivity
import com.chiller3.rsaf.files.PhoneAccess
import com.chiller3.rsaf.files.PhoneStore
import com.chiller3.rsaf.files.TransferRequest
import com.chiller3.rsaf.files.TransferResult
import com.chiller3.rsaf.rclone.RcloneRpc
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.Locale
import kotlin.random.Random

@RunWith(AndroidJUnit4::class)
class FilesTest {
    companion object {
        private const val CLOUD = "Mon kDrive"
        private const val VAULT = "Mon coffre"
    }

    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private lateinit var appContext: Context
    // The language that the user sees.
    private lateinit var frenchContext: Context
    private lateinit var cloudDir: File
    private lateinit var phoneDir: File

    private val cloud get() = CloudStore.root(CLOUD)
    private val vault get() = CloudStore.root(VAULT)
    private val phone get() = PhoneStore.item(phoneDir)

    private fun shell(command: String): String =
        ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand(command),
        ).use { it.readBytes().decodeToString() }

    @Before
    fun setUp() {
        appContext = instrumentation.targetContext
        frenchContext = appContext.createConfigurationContext(
            Configuration(appContext.resources.configuration).apply { setLocale(Locale.FRENCH) })
        AppLock.onAuthSuccess()

        // This is what the user does on the page that Android opens.
        shell("appops set --uid ${appContext.packageName} MANAGE_EXTERNAL_STORAGE allow")
        repeat(50) {
            if (!PhoneAccess.hasAll(appContext)) {
                Thread.sleep(100)
            }
        }
        assertTrue(PhoneAccess.hasAll(appContext))

        cloudDir = File(appContext.cacheDir, "files-test")
        cloudDir.deleteRecursively()
        cloudDir.mkdirs()
        phoneDir = File(PhoneAccess.phoneRoot, "Download/files-test")
        phoneDir.deleteRecursively()
        assertTrue(phoneDir.mkdirs())

        RcloneRpc.createRemote(CLOUD, "alias", mapOf("remote" to cloudDir.toString()))
        RcloneRpc.createRemote(VAULT, "crypt", mapOf(
            "remote" to "$CLOUD:Coffre",
            "password" to "password",
            "password2" to "password2",
        ))
        RcloneRpc.mkdir("$VAULT:")
    }

    @After
    fun tearDown() {
        AppLock.onAuthSuccess()

        RcloneRpc.deleteRemote(VAULT)
        RcloneRpc.deleteRemote(CLOUD)
        cloudDir.deleteRecursively()
        phoneDir.deleteRecursively()
    }

    private fun list(dir: FileItem): List<FileItem> {
        val store = FileStore.of(appContext, dir.uri)
        if (store is CloudStore) {
            store.forget(dir)
        }
        return store.list(dir).sortedBy { it.name }
    }

    private fun names(dir: FileItem) = list(dir).map { it.name }

    private fun child(dir: FileItem, name: String) = list(dir).first { it.name == name }

    private fun transfer(
        source: FileItem,
        parent: FileItem,
        target: FileItem,
        move: Boolean = false,
        conflict: Conflict = Conflict.KEEP_BOTH,
    ): TransferResult = FileTransfer(
        appContext, TransferRequest(listOf(source), setOf(parent), target, move, conflict)).run()

    private fun assertSuccess(files: Int, result: TransferResult) =
        assertEquals(TransferResult(files, 0, emptyList(), false), result)

    @Test
    fun transferBetweenAllStores() {
        val data = Random.nextBytes(2 * 1024 * 1024 + 5)
        val modified = 1_700_000_000_000

        File(phoneDir, "Dossier/vide").mkdirs()
        File(phoneDir, "Dossier/sous").mkdirs()
        File(phoneDir, "Dossier/sous/data.bin").writeBytes(data)
        File(phoneDir, "Dossier/sous/data.bin").setLastModified(modified)
        File(phoneDir, "Dossier/zéro.txt").writeBytes(byteArrayOf())

        // Phone -> encrypted folder. Nothing readable must arrive in the cloud.
        assertSuccess(2, transfer(child(phone, "Dossier"), phone, vault))
        assertEquals(listOf("sous", "vide", "zéro.txt"), names(child(vault, "Dossier")))
        assertFalse(cloudDir.walk().any { "Dossier" in it.name || "data" in it.name })
        assertEquals(listOf("Dossier"), names(phone))

        // Encrypted folder -> cloud, moving.
        assertSuccess(2, transfer(child(vault, "Dossier"), vault, cloud, move = true))
        assertEquals(emptyList<String>(), names(vault))
        assertTrue(File(cloudDir, "Dossier/sous/data.bin").readBytes().contentEquals(data))

        // Cloud -> phone, where a folder with this name still exists.
        assertSuccess(2, transfer(child(cloud, "Dossier"), cloud, phone))
        assertEquals(listOf("Dossier", "Dossier (1)"), names(phone))
        val copy = File(phoneDir, "Dossier (1)/sous/data.bin")
        assertTrue(copy.readBytes().contentEquals(data))
        assertEquals(modified, copy.lastModified())

        // Within the phone and within the cloud, which does not copy anything.
        assertSuccess(1, transfer(
            child(child(phone, "Dossier (1)"), "sous"), child(phone, "Dossier (1)"), phone, true))
        assertEquals(listOf("Dossier", "Dossier (1)", "sous"), names(phone))
        assertSuccess(1, transfer(
            child(child(cloud, "Dossier"), "sous"), child(cloud, "Dossier"), cloud, true))
        assertEquals(listOf("Coffre", "Dossier", "sous"), names(cloud))

        // There must not be any temporary files left.
        assertFalse(phoneDir.walk().any { it.name.endsWith(".part") })
    }

    @Test
    fun existingFiles() {
        File(phoneDir, "a.txt").writeText("new")
        File(cloudDir, "a.txt").writeText("old!!")
        val source = child(phone, "a.txt")
        val target = File(cloudDir, "a.txt")

        // Moving must not delete what was not copied.
        assertEquals(
            TransferResult(0, 1, emptyList(), false),
            transfer(source, phone, cloud, true, Conflict.SKIP),
        )
        assertEquals("old!!", target.readText())
        assertTrue(File(phoneDir, "a.txt").exists())

        assertSuccess(1, transfer(source, phone, cloud))
        assertEquals("old!!", target.readText())
        assertEquals("new", File(cloudDir, "a (1).txt").readText())

        assertSuccess(1, transfer(source, phone, cloud, true, Conflict.REPLACE))
        assertEquals("new", target.readText())
        assertFalse(File(phoneDir, "a.txt").exists())

        // The other direction.
        File(phoneDir, "A.txt").writeText("phone")
        assertSuccess(1, transfer(child(cloud, "a.txt"), cloud, phone, false, Conflict.REPLACE))
        assertEquals(listOf("a.txt"), names(phone).map { it.lowercase() })
        assertEquals("new", File(phoneDir, "a.txt").readText())
    }

    @Test
    fun failuresKeepTheSource() {
        File(phoneDir, "a.txt").writeText("a")
        val source = child(phone, "a.txt")
        // The folder is a file, so nothing can be created in it.
        File(cloudDir, "blocked").writeText("")
        val target = CloudStore.root(CLOUD).copy(uri = CloudStore.uri("$CLOUD:blocked"))

        val result = transfer(source, phone, target, move = true)
        assertEquals(1, result.failures.size)
        assertEquals(0, result.files)
        assertTrue(File(phoneDir, "a.txt").exists())

        // Replacing a file with itself would destroy it.
        val same = transfer(source, phone, phone, true, Conflict.REPLACE)
        assertEquals(1, same.failures.size)
        assertEquals("a", File(phoneDir, "a.txt").readText())
    }

    // Everything below uses the app like a user does.

    private fun nodes(): List<AccessibilityNodeInfo> {
        val root = instrumentation.uiAutomation.rootInActiveWindow
            ?.takeIf { it.packageName == appContext.packageName }
            ?: return emptyList()
        val result = mutableListOf(root)
        var index = 0
        while (index < result.size) {
            val node = result[index++]
            for (i in 0 until node.childCount) {
                node.getChild(i)?.let(result::add)
            }
        }
        return result
    }

    private fun waitFor(text: String): AccessibilityNodeInfo {
        repeat(100) {
            nodes().find { it.text?.toString() == text || it.contentDescription?.toString() == text }
                ?.let { return it }
            Thread.sleep(200)
        }

        throw AssertionError("'$text' not found in ${nodes().mapNotNull { it.text }}")
    }

    private fun waitUntilGone(text: String) {
        repeat(100) {
            if (nodes().none { it.text?.toString() == text }) {
                return
            }
            Thread.sleep(200)
        }

        throw AssertionError("'$text' is still visible")
    }

    private fun string(id: Int) = frenchContext.getString(id)

    private fun perform(text: String, action: Int) {
        repeat(20) {
            var node: AccessibilityNodeInfo? = waitFor(text)
            while (node != null) {
                if (node.actionList.any { it.id == action } && node.performAction(action)) {
                    // Wait for the reaction.
                    Thread.sleep(500)
                    return
                }
                node = node.parent
            }
            Thread.sleep(200)
        }

        throw AssertionError("Action not possible: $text")
    }

    private fun click(text: String) = perform(text, AccessibilityNodeInfo.ACTION_CLICK)

    private fun clickTab(name: String) {
        val description = frenchContext.getString(R.string.files_tab_desc, name)
        val scroll = AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_FORWARD

        repeat(20) {
            if (nodes().any { it.contentDescription?.toString() == description }) {
                click(description)
                return
            }
            nodes().find {
                it.className?.toString() == "android.widget.HorizontalScrollView"
                        && scroll in it.actionList
            }?.performAction(scroll.id)
            Thread.sleep(300)
        }

        throw AssertionError("No tab for '$name'")
    }

    private fun longClick(text: String) = perform(text, AccessibilityNodeInfo.ACTION_LONG_CLICK)

    /** CI saves these, so the result can be looked at. */
    private fun screenshot(name: String) {
        val dir = InstrumentationRegistry.getArguments().getString("additionalTestOutputDir")
            ?: return
        // Let the loading of thumbnails and animations finish.
        Thread.sleep(1500)

        val bitmap = instrumentation.uiAutomation.takeScreenshot() ?: return
        File(dir).mkdirs()
        File(dir, "$name.png").outputStream().use {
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

    @Test
    fun useExplorer() {
        val localeManager = appContext.getSystemService(LocaleManager::class.java)
        localeManager.applicationLocales = LocaleList.forLanguageTags("fr")

        try {
            createImage(File(cloudDir, "Vacances.jpg"))
            File(cloudDir, "Notes.txt").writeText("Première ligne\nDeuxième ligne")
            File(cloudDir, "Factures").mkdirs()

            appContext.startActivity(
                Intent(appContext, FilesActivity::class.java).addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
            // The files of the phone, the cloud, and the encrypted folder are visible right away.
            waitFor("Download")
            waitFor("Factures")
            waitFor(VAULT)
            screenshot("1-accueil")

            clickTab(CLOUD)
            waitUntilGone("Download")
            waitFor("Factures")
            // What is encrypted is only shown decrypted.
            waitUntilGone("Coffre")
            screenshot("2-cloud")

            click(string(R.string.files_action_settings))
            waitFor(string(R.string.pref_header_setup))
            screenshot("3-parametres")
            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
            waitFor("Factures")

            click("Notes.txt")
            waitFor("Deuxième ligne")
            screenshot("4-texte")
            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)

            click("Vacances.jpg")
            waitFor("Vacances.jpg")
            screenshot("5-photo")
            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)

            // Copy two files into the encrypted folder.
            waitFor("Factures")
            longClick("Vacances.jpg")
            click("Notes.txt")
            screenshot("6-selection")
            click(string(R.string.files_action_copy))
            clickTab(VAULT)
            waitFor(string(R.string.files_empty))
            screenshot("7-coller")
            click(string(R.string.files_action_paste))
            waitFor("Vacances.jpg")
            waitFor("Notes.txt")
            screenshot("8-coffre")
            assertEquals(listOf("Notes.txt", "Vacances.jpg"), names(vault))

            // Delete one of them again.
            longClick("Notes.txt")
            click(string(R.string.files_action_delete))
            screenshot("9-supprimer")
            click(string(R.string.files_action_delete))
            repeat(50) {
                if (names(vault).size > 1) {
                    Thread.sleep(200)
                }
            }
            assertEquals(listOf("Vacances.jpg"), names(vault))
        } finally {
            localeManager.applicationLocales = LocaleList.getEmptyLocaleList()
        }
    }
}
