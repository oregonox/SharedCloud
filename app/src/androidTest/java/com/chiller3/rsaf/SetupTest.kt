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
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.settings.SettingsActivity
import com.chiller3.rsaf.setup.FriendlyError
import com.chiller3.rsaf.setup.SecretClipboard
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupRules
import com.chiller3.rsaf.setup.SetupType
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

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

        base = "testing." + RandomUtils.generatePassword(16, RandomUtils.ASCII_ALPHANUMERIC)
        vault = "$base-vault"
        rootDir = File(appContext.cacheDir, base)
        rootDir.mkdirs()

        RcloneRpc.createRemote(base, "alias", mapOf("remote" to rootDir.toString()))
    }

    @After
    fun tearDown() {
        AppLock.onAuthSuccess()

        for (remote in arrayOf(vault, base)) {
            if (remote in RcloneRpc.remoteNames) {
                RcloneRpc.deleteRemote(remote)
            }
        }
        rootDir.deleteRecursively()
    }

    @Test
    fun extractKdriveId() {
        val prefix = "https://ksuite.infomaniak.com/111/kdrive/app"

        assertEquals("222", SetupRules.extractKdriveId("$prefix/drive/222/files/5"))
        assertEquals("222", SetupRules.extractKdriveId(" $prefix/drive/222 "))
        assertEquals("222", SetupRules.extractKdriveId("$prefix/drive/222?a=b"))
        assertNull(SetupRules.extractKdriveId("$prefix/drive/"))
        assertNull(SetupRules.extractKdriveId("$prefix/drive/22a/files"))
        assertNull(SetupRules.extractKdriveId("https://ksuite.infomaniak.com/111/kdrive"))
        assertNull(SetupRules.extractKdriveId("222"))
    }

    @Test
    fun validateInput() {
        val id = "1-a.apps.googleusercontent.com"

        assertTrue(SetupRules.isValidGoogleClient("", ""))
        assertTrue(SetupRules.isValidGoogleClient(id, "secret"))
        assertFalse(SetupRules.isValidGoogleClient(id, ""))
        assertFalse(SetupRules.isValidGoogleClient("", "secret"))
        assertFalse(SetupRules.isValidGoogleClient("a", "secret"))
        assertFalse(SetupRules.isValidGoogleClient(id, "sec ret"))

        assertTrue(SetupRules.isValidFolder(SetupRules.DEFAULT_VAULT_FOLDER))
        assertFalse(SetupRules.isValidFolder(""))
        assertFalse(SetupRules.isValidFolder(".."))
        assertFalse(SetupRules.isValidFolder("a/b"))

        assertEquals("a", SetupRules.uniqueName("a", listOf("b")))
        assertEquals("a-3", SetupRules.uniqueName("a", listOf("a", "a-2")))

        assertTrue(SetupRules.isSavedPassword("abcdefgh", "efgh"))
        assertFalse(SetupRules.isSavedPassword("abcdefgh", "EFGH"))
        assertFalse(SetupRules.isSavedPassword("abcdefgh", "h"))
        assertFalse(SetupRules.isSavedPassword("abcdefgh", ""))
    }

    @Test
    fun classifyErrors() {
        val messages = mapOf(
            "Get \"https://x\": dial tcp: lookup x: no such host" to FriendlyError.OFFLINE,
            "oauth2: \"invalid_grant\" \"Token has been expired or revoked.\"" to
                    FriendlyError.SESSION_EXPIRED,
            "googleapi: Error 403: The user's Drive storage quota has been exceeded., " +
                    "storageQuotaExceeded" to FriendlyError.QUOTA_FULL,
            "googleapi: Error 403: Quota exceeded for quota metric 'Queries', rateLimitExceeded" to
                    FriendlyError.RATE_LIMITED,
            "response error: Wrong email or password email_or_password_wrong" to
                    FriendlyError.WRONG_PASSWORD,
            "response error: Please enter 2FA enter_2fa" to FriendlyError.WRONG_2FA,
        )

        for ([message, expected] in messages) {
            assertEquals(message, expected, FriendlyError.classify(message))
        }

        assertNull(FriendlyError.classify("directory not found"))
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
