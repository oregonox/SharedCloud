/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** These run on the computer and do not need an emulator. */
class SetupRulesTest {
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
    fun validateAccountName() {
        for (name in arrayOf("", "kDrive Travail", "Été-2", "moi@exemple.fr")) {
            assertTrue(name, SetupRules.isValidAccountName(name))
        }
        for (name in arrayOf(" a", "a ", "-a", "a:b", "a/b", "a,b", "[a]")) {
            assertFalse(name, SetupRules.isValidAccountName(name))
        }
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

        // The secret is entered after the ID.
        assertTrue(SetupRules.isValidGoogleClientId(""))
        assertTrue(SetupRules.isValidGoogleClientId(id))
        assertFalse(SetupRules.isValidGoogleClientId("a"))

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
            "filen: cannot send request: Post \"https://x\": tls: failed to verify certificate: " +
                    "x509: certificate signed by unknown authority" to
                    FriendlyError.UNTRUSTED_CERTIFICATE,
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
}
