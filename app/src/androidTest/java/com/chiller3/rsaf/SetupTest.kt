/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.provider.DocumentsContract
import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.chiller3.rsaf.rclone.AuthorizeService
import com.chiller3.rsaf.rclone.AuthorizeWatcher
import com.chiller3.rsaf.rclone.Authorizer
import com.chiller3.rsaf.rclone.RcloneConfig
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.settings.SettingsActivity
import com.chiller3.rsaf.setup.SecretClipboard
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupRules
import com.chiller3.rsaf.setup.SetupType
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

@RunWith(AndroidJUnit4::class)
class SetupTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private lateinit var appContext: Context
    private lateinit var base: String
    private lateinit var vault: String
    private lateinit var rootDir: File

    @Before
    fun setUp() {
        appContext = instrumentation.targetContext
        AppLock.onAuthSuccess()
        // This is about the interface that only exists on Android, unlike SharedTest.
        Preferences(appContext).classicFiles = true

        base = "testing." + RandomUtils.generatePassword(16, RandomUtils.ASCII_ALPHANUMERIC)
        vault = "$base-vault"
        rootDir = File(appContext.cacheDir, base)
        rootDir.mkdirs()

        RcloneRpc.createRemote(base, "alias", mapOf("remote" to rootDir.toString()))
    }

    @After
    fun tearDown() {
        AppLock.onAuthSuccess()
        Preferences(appContext).classicFiles = false

        for (remote in arrayOf(vault, base)) {
            if (remote in RcloneRpc.remoteNames) {
                RcloneRpc.deleteRemote(remote)
            }
        }
        rootDir.deleteRecursively()
    }

    @Test
    fun createVault() {
        val password = "correct horse battery staple"
        val folder = SetupRules.DEFAULT_VAULT_FOLDER

        RcloneRpc.createRemote(vault, "crypt", mapOf(
            "remote" to "$base:$folder",
            "password" to password,
            "password2" to password,
        ))
        RcloneRpc.mkdir("$vault:")

        assertEquals(listOf(folder), RcloneRpc.listNames("$base:"))
        assertEquals(emptyList<String>(), RcloneRpc.listNames("$vault:"))

        val config = RcloneRpc.remoteConfigsRaw[vault]!!
        // Everything but the custom option is stock rclone and there are no non-default options.
        assertEquals(
            setOf("type", "remote", "password", "password2", "rsaf:soft_blocked"),
            config.keys,
        )
        assertEquals("true", config["rsaf:soft_blocked"])
        assertNotEquals(password, config["password"])
        assertNotEquals(password, config["password2"])
    }

    @Test
    fun filesInaccessibleWhenLocked() {
        val uri = DocumentsContract.buildChildDocumentsUri(BuildConfig.DOCUMENTS_AUTHORITY, "$base:")
        val query = {
            appContext.contentResolver.query(uri, null, null, null)!!.use {
                it.extras.getString(DocumentsContract.EXTRA_ERROR)
            }
        }

        assertNull(query())

        assertTrue(Preferences(appContext).requireAuth)
        AppLock.onLock()

        assertEquals(appContext.getString(R.string.error_locked), query())
    }

    private fun AccessibilityNodeInfo.texts(): Sequence<String> = sequence {
        text?.let { yield(it.toString()) }

        for (i in 0 until childCount) {
            getChild(i)?.let { yieldAll(it.texts()) }
        }
    }

    private fun screenTexts(): List<String> =
        instrumentation.uiAutomation.rootInActiveWindow
            ?.takeIf { it.packageName == appContext.packageName }
            ?.texts()
            ?.toList()
            ?: emptyList()

    private fun start(intent: Intent) {
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK)
        appContext.startActivity(intent)
    }

    private fun waitForText(text: String) {
        repeat(150) {
            if (text in screenTexts()) {
                return
            }
            Thread.sleep(200)
        }

        throw AssertionError("'$text' not found in ${screenTexts()}")
    }

    @Test
    fun screensOpen() {
        start(Intent(appContext, SettingsActivity::class.java))
        waitForText(appContext.getString(R.string.pref_header_setup))
        waitForText(appContext.getString(R.string.setup_kdrive_name))

        val screens = mapOf(
            SetupType.GOOGLE_DRIVE to R.string.setup_google_intro,
            SetupType.KDRIVE to R.string.setup_kdrive_intro,
            SetupType.FILEN to R.string.setup_filen_intro,
            SetupType.VAULT to R.string.setup_vault_intro,
        )

        for ([type, text] in screens) {
            start(SetupActivity.createIntent(appContext, type))
            waitForText(appContext.getString(text))
        }
    }

    @Test
    fun copiedSecretIsCleared() {
        // The clipboard can only be read by the app that is in the foreground.
        start(SetupActivity.createIntent(appContext, SetupType.VAULT))
        waitForText(appContext.getString(R.string.setup_vault_intro))

        val clipboard = appContext.getSystemService(ClipboardManager::class.java)

        instrumentation.runOnMainSync { SecretClipboard.copy(appContext, "secret", 2000) }
        assertTrue(clipboard.hasPrimaryClip())
        Thread.sleep(4000)
        assertFalse(clipboard.hasPrimaryClip())

        // Something else that was copied in the meantime must be left alone.
        instrumentation.runOnMainSync {
            SecretClipboard.copy(appContext, "secret", 1000)
            clipboard.setPrimaryClip(ClipData.newPlainText("other", "other"))
        }
        Thread.sleep(3000)
        assertTrue(clipboard.hasPrimaryClip())
        clipboard.clearPrimaryClip()
    }

    @Test
    fun lockAfterInactivity() {
        val prefs = Preferences(appContext)
        val oldTimeout = prefs.inactivityTimeout

        try {
            prefs.inactivityTimeout = 2
            val timeoutMs = prefs.inactivityTimeout * 1000L

            // Coming back in time does not require authentication.
            AppLock.onAuthSuccess()
            AppLock.onAppPause()
            assertFalse(AppLock.isLocked)
            AppLock.onAppResume()
            assertFalse(AppLock.isLocked)

            createSecretFile().use { it.write("hello".toByteArray()) }

            AppLock.onAppPause()
            Thread.sleep(timeoutMs + 500)
            assertTrue(AppLock.isLocked)
            waitUntilNoLocalCopies()
            AppLock.onAppResume()
            assertTrue(AppLock.isLocked)
        } finally {
            prefs.inactivityTimeout = oldTimeout
        }
    }

    private fun createSecretFile(): OutputStream {
        val root = DocumentsContract.buildDocumentUri(BuildConfig.DOCUMENTS_AUTHORITY, "$base:")
        val uri = DocumentsContract.createDocument(
            appContext.contentResolver, root, "text/plain", "secret.txt")!!

        return appContext.contentResolver.openOutputStream(uri)!!
    }

    private fun localCopies(): List<File> =
        File(appContext.filesDir, "rclone/vfs").walk()
            .filter { it.isFile && it.name == "secret.txt" }
            .toList()

    private fun waitUntilNoLocalCopies() {
        // This is way less than what the regular cleanup takes.
        repeat(50) {
            if (localCopies().isNotEmpty()) {
                Thread.sleep(200)
            }
        }
        assertEquals(emptyList<File>(), localCopies())
    }

    @Test
    fun localCopiesAreDeletedWhenLocked() {
        createSecretFile().use {
            it.write("hello".toByteArray())
            it.flush()

            // Files that are still open must survive.
            AppLock.onLock()
            Thread.sleep(2000)
            assertEquals(1, localCopies().size)
        }

        waitUntilNoLocalCopies()
        assertEquals("hello", File(rootDir, "secret.txt").readText())
    }

    @Test
    fun exportAndImportConfiguration() {
        val password = RcloneConfig.Password("password")
        val exported = ByteArrayOutputStream().also {
            RcloneConfig.exportConfiguration(it, password)
        }.toByteArray()
        assertTrue(exported.decodeToString().contains("RCLONE_ENCRYPT_V0"))

        RcloneRpc.deleteRemote(base)

        // The current configuration must not be affected by failures.
        assertThrows(RcloneConfig.BadPasswordException::class.java) {
            RcloneConfig.importConfiguration(exported.inputStream(), RcloneConfig.Password("bad"))
        }
        assertFalse(base in RcloneRpc.remoteNames)

        RcloneConfig.importConfiguration(exported.inputStream(), password)
        assertTrue(base in RcloneRpc.remoteNames)
    }

    @Test
    fun authorizeCanBeRestartedAndCancelled() {
        val urls = LinkedBlockingQueue<String>()
        val watcher = AuthorizeWatcher(object : Authorizer.AuthorizeListener {
            override fun onAuthorizeUrl(url: String) {
                urls.add(url)
            }

            override fun onAuthorizeCode(code: String) {}
        })

        // Services can only be started while the app is in the foreground.
        start(SetupActivity.createIntent(appContext, SetupType.KDRIVE))
        waitForText(appContext.getString(R.string.setup_kdrive_intro))

        fun authorize(type: String) = appContext.startForegroundService(
            AuthorizeService.createStartIntent(appContext, Authorizer.buildCmd(type)))
        fun cancel() = appContext.startService(AuthorizeService.createCancelIntent(appContext))
        fun nextUrl() = urls.poll(20, TimeUnit.SECONDS)

        instrumentation.runOnMainSync { watcher.bind(appContext) }
        try {
            authorize("drive")
            val first = nextUrl()
            assertNotNull(first)

            // Same request, like after rotating the screen.
            authorize("drive")
            assertNull(urls.poll(2, TimeUnit.SECONDS))

            // A different request replaces the old one.
            authorize("kdrive")
            val second = nextUrl()
            assertNotNull(second)
            assertNotEquals(first, second)

            // Cancel and immediately retry.
            cancel()
            authorize("kdrive")
            val third = nextUrl()
            assertNotNull(third)
            assertNotEquals(second, third)

            cancel()
            repeat(50) {
                if (RcloneRpc.authorizeUrl() != null) {
                    Thread.sleep(200)
                }
            }
            assertNull(RcloneRpc.authorizeUrl())
            // The app crashes after a few seconds if startForeground() is not called.
            Thread.sleep(6000)
        } finally {
            cancel()
            instrumentation.runOnMainSync { watcher.unbind(appContext) }
        }
    }

    @Test
    fun accessDeniedWithoutScreenLock() {
        // The emulator does not have a screen lock.
        AppLock.onLock()
        start(Intent(appContext, SettingsActivity::class.java))

        repeat(25) {
            assertFalse(appContext.getString(R.string.pref_header_setup) in screenTexts())
            Thread.sleep(200)
        }
        assertTrue(AppLock.isLocked)
    }
}
