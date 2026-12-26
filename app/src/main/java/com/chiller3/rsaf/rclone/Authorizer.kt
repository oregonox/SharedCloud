/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.rclone

import android.util.Log
import com.chiller3.rsaf.binding.rcbridge.RbError
import com.chiller3.rsaf.binding.rcbridge.Rcbridge
import java.io.IOException

/**
 * A class that does what `rclone authorize` does.
 *
 * MesDrives: Upstream reads the token from logcat. We get it directly from rcbridge instead so that
 * tokens are never logged.
 */
object Authorizer {
    private val TAG = Authorizer::class.java.simpleName

    private const val POLL_INTERVAL_MS = 100L

    /**
     * Parse the `rclone authorize` command in the format rclone provides in the config question.
     *
     * We don't need a sophisticated parser. The string comes from oauthutil.ConfigOAuth() and the
     * arguments produced are `rclone`, `authorize`, a backend name, and an optional base64-encoded
     * string.
     */
    private fun parseCmd(cmdString: String): List<String> =
        cmdString.replace("\"", "")
            .split("\\s+".toRegex())
            .apply {
                if (size < 3 || this[0] != "rclone" || this[1] != "authorize") {
                    // The arguments may contain a client secret.
                    throw IllegalArgumentException("Invalid authorize command")
                }
            }
            .drop(2)

    /** Build the command for authorizing a backend with an optional custom OAuth client. */
    fun buildCmd(type: String, clientId: String = "", clientSecret: String = ""): String =
        if (clientId.isEmpty()) {
            "rclone authorize $type"
        } else {
            "rclone authorize $type $clientId $clientSecret"
        }

    /**
     * Start an `rclone authorize` server and wait for the URL and token.
     *
     * [listener]'s callbacks are invoked on the calling thread. [AuthorizeListener.onAuthorizeUrl]
     * will be called as soon as the URL is known so that it can be shown to the user. Once the user
     * visits the URL and completes the authorization, the token will be reported via
     * [AuthorizeListener.onAuthorizeCode].
     *
     * [isCancelled] is regularly checked. There is no way to miss a cancellation, even if it happens
     * while the server is still starting.
     *
     * @throws IOException if the authorization failed or was cancelled
     */
    fun authorizeBlocking(
        cmd: String,
        listener: AuthorizeListener,
        isCancelled: () -> Boolean = { false },
    ) {
        synchronized(this) {
            val args = parseCmd(cmd)
            var code: String? = null
            var errorMsg: String? = null

            val server = Thread {
                Log.d(TAG, "Starting authorize server for ${args[0]}")

                val error = RbError()
                val result = Rcbridge.rbAuthorizeCapture(args.joinToString("\u0000"), error)
                if (result != null) {
                    code = result.value
                } else {
                    errorMsg = error.msg
                }

                Log.d(TAG, "Stopped authorize server")
            }.apply { start() }

            var urlReported = false

            try {
                while (server.isAlive) {
                    if (isCancelled()) {
                        cancel()
                    } else if (!urlReported) {
                        RcloneRpc.authorizeUrl()?.let {
                            urlReported = true
                            listener.onAuthorizeUrl(it)
                        }
                    }

                    server.join(POLL_INTERVAL_MS)
                }
            } catch (e: Exception) {
                cancel()
                throw e
            } finally {
                server.join()
            }

            code?.let(listener::onAuthorizeCode) ?: throw IOException(errorMsg)
        }
    }

    /**
     * Try to cancel the running `rclone authorize` server.
     *
     * This function is idempotent and does not throw exceptions.
     */
    private fun cancel() {
        try {
            RcloneRpc.authorizeCancel()
        } catch (e: Exception) {
            Log.w(TAG, "Error when cancelling authorize server", e)
        }
    }

    interface AuthorizeListener {
        fun onAuthorizeUrl(url: String)

        fun onAuthorizeCode(code: String)

        fun onAuthorizeError(error: String) {}
    }
}
