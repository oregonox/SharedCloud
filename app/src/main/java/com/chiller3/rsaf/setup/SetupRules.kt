/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

/** Input validation for the guided setup. There are no dependencies on Android or rclone here. */
object SetupRules {
    const val DEFAULT_VAULT_FOLDER = "Coffre"

    /** For the temporary copy of an account while trying new credentials. */
    const val TEST_SUFFIX = "-mesdrives-test"

    private const val GOOGLE_CLIENT_ID_SUFFIX = ".apps.googleusercontent.com"

    // Only what comes after /drive/. The other number in the URL is the account ID.
    private val KDRIVE_URL = "/drive/([0-9]+)(?:[/?#]|$)".toRegex()

    /** Letters and digits, minus the ones that are easily confused when written down. */
    val PASSWORD_ALPHABET: List<Int> =
        (('a'..'z') + ('A'..'Z') + ('0'..'9')).filter { it !in "0Oo1lI" }.map { it.code }
    const val PASSWORD_LENGTH = 32
    const val CONFIRM_LENGTH = 4

    fun extractKdriveId(url: String): String? =
        KDRIVE_URL.find(url.trim())?.groupValues?.get(1)

    /** The ID alone, which is optional. */
    fun isValidGoogleClientId(clientId: String): Boolean =
        clientId.isEmpty()
                || (clientId.endsWith(GOOGLE_CLIENT_ID_SUFFIX) && clientId.none(::isUnsafe))

    // These would break the authorize command.
    private fun isUnsafe(c: Char) = c.isWhitespace() || c == '"'

    /** Both are empty for the shared client or both are set for a personal client. */
    fun isValidGoogleClient(clientId: String, clientSecret: String): Boolean =
        if (clientId.isEmpty()) {
            clientSecret.isEmpty()
        } else {
            isValidGoogleClientId(clientId)
                    && clientSecret.isNotEmpty()
                    && clientSecret.none(::isUnsafe)
        }

    fun isValidFolder(folder: String): Boolean =
        folder.isNotBlank()
                && folder == folder.trim()
                && folder != "."
                && folder != ".."
                && folder.none { it in "/\\:\"" || it.isISOControl() }

    /** The same rules as in rclone, but without characters that are easy to get wrong. */
    fun isValidAccountName(name: String): Boolean =
        name.isEmpty() || (name.length <= 40
                && name == name.trim()
                && (name.first().isLetterOrDigit())
                && name.all { it.isLetterOrDigit() || it in " _-.+@" })

    fun uniqueName(base: String, existing: Collection<String>): String =
        generateSequence(1) { it + 1 }
            .map { if (it == 1) base else "$base-$it" }
            .first { it !in existing }

    fun isSavedPassword(password: String, lastChars: String): Boolean =
        lastChars.length == CONFIRM_LENGTH && password.endsWith(lastChars)
}
