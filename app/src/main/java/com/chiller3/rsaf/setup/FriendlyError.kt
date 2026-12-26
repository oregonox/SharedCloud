/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.setup

import android.content.Context
import androidx.annotation.StringRes
import com.chiller3.rsaf.R
import com.chiller3.rsaf.extension.toSingleLineString

/**
 * Common failures that the user can do something about.
 *
 * rclone and the backends do not have structured errors for these, so there's no choice but to look
 * for well-known strings in the message. The first match wins, so the order matters.
 */
enum class FriendlyError(@param:StringRes val message: Int, private vararg val markers: String) {
    LOCKED(
        R.string.error_locked,
        "inaccessible while app is locked",
    ),
    WRONG_2FA(
        R.string.error_wrong_2fa,
        "enter_2fa",
        "wrong_2fa",
        "invalid_2fa",
    ),
    WRONG_PASSWORD(
        R.string.error_wrong_password,
        "email_or_password_wrong",
        "wrong_password",
        "bad password",
        "message authentication failed",
    ),
    // This must come before QUOTA_FULL because Google calls both of them quotas.
    RATE_LIMITED(
        R.string.error_rate_limited,
        "ratelimitexceeded",
        "rate limit",
        "quota exceeded for quota metric",
        "too many requests",
        "error 429",
    ),
    QUOTA_FULL(
        R.string.error_quota_full,
        "quota",
        "insufficient storage",
        "storage limit",
        "max storage",
        "max_storage",
        "not enough space",
        "no space left",
    ),
    BAD_CLIENT(
        R.string.error_bad_client,
        "invalid_client",
        "unauthorized_client",
    ),
    CANCELLED(
        R.string.error_auth_cancelled,
        "access_denied",
        "authentication was cancelled",
    ),
    SESSION_EXPIRED(
        R.string.error_session_expired,
        "invalid_grant",
        "token expired",
        "couldn't fetch token",
        "empty token found",
        "api_key_not_found",
        "invalid_api_key",
        "invalid credentials",
        "unauthorized",
        "error 401",
    ),
    // This must come before OFFLINE because the request can't be sent in this case either.
    UNTRUSTED_CERTIFICATE(
        R.string.error_untrusted_certificate,
        "certificate signed by unknown authority",
    ),
    OFFLINE(
        R.string.error_offline,
        "no such host",
        "network is unreachable",
        "no route to host",
        "dial tcp",
        "connection refused",
        "connection reset",
        "handshake timeout",
        "i/o timeout",
        "deadline exceeded",
        "cannot send request",
        "no address associated with hostname",
    );

    companion object {
        fun classify(message: String): FriendlyError? {
            val lower = message.lowercase()
            return entries.find { e -> e.markers.any { it in lower } }
        }
    }
}

/** A clear message for [FriendlyError]s or the technical message otherwise. */
fun friendlyMessage(context: Context, message: String): String =
    FriendlyError.classify(message)?.let { context.getString(it.message) } ?: message

fun Throwable.toFriendlyString(context: Context): String =
    friendlyMessage(context, toSingleLineString())
