/*
 * SPDX-FileCopyrightText: 2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.rclone

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Binder
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Log
import androidx.core.app.ServiceCompat
import com.chiller3.rsaf.Notifications

class AuthorizeService : Service() {
    companion object {
        private val TAG = AuthorizeService::class.java.simpleName

        private val ACTION_START = "${AuthorizeService::class.java.canonicalName}.start"
        private val ACTION_CANCEL = "${AuthorizeService::class.java.canonicalName}.cancel"

        private const val EXTRA_CMD = "cmd"

        fun createStartIntent(context: Context, cmd: String) =
            Intent(context, AuthorizeService::class.java).apply {
                action = ACTION_START
                putExtra(EXTRA_CMD, cmd)
            }

        fun createCancelIntent(context: Context) =
            Intent(context, AuthorizeService::class.java).apply {
                action = ACTION_CANCEL
            }

        fun createBindIntent(context: Context) = Intent(context, AuthorizeService::class.java)
    }

    private lateinit var notifications: Notifications
    private val handler = Handler(Looper.getMainLooper())
    private var lastStartId = 0
    // Only accessed on the main thread. This is null once the request has completed.
    private var request: Request? = null
    // This is needed for detecting whether a request is for the same command. It may contain a client
    // secret, so it's forgotten along with the result.
    private var lastCmd: String? = null
    private var authorizeUrl: String? = null
        set(url) {
            synchronized(listeners) {
                field = url

                if (url != null) {
                    for (listener in listeners) {
                        listener.onAuthorizeUrl(url)
                    }
                }
            }
        }
    private var authorizeCode: String? = null
        set(code) {
            synchronized(listeners) {
                field = code

                if (code != null) {
                    for (listener in listeners) {
                        listener.onAuthorizeCode(code)
                    }
                }
            }
        }
    private var authorizeError: String? = null
        set(error) {
            synchronized(listeners) {
                field = error

                if (error != null) {
                    for (listener in listeners) {
                        listener.onAuthorizeError(error)
                    }
                }
            }
        }
    private val listeners = HashSet<Authorizer.AuthorizeListener>()

    /** A single authorization. Nothing is reported to the listeners after it is cancelled. */
    private inner class Request(private val cmd: String) : Authorizer.AuthorizeListener {
        @Volatile
        var cancelled = false

        fun start() {
            Thread {
                try {
                    // If a cancelled request is still shutting down, then this waits for it.
                    Authorizer.authorizeBlocking(cmd, this) { cancelled }
                } catch (e: Exception) {
                    Log.e(TAG, "Failed to run authorizer", e)
                    onAuthorizeError(e.message ?: "")
                } finally {
                    handler.post { onRequestCompleted(this) }
                }
            }.start()
        }

        private fun report(block: () -> Unit) {
            synchronized(listeners) {
                if (!cancelled) {
                    block()
                }
            }
        }

        override fun onAuthorizeUrl(url: String) = report { authorizeUrl = url }

        override fun onAuthorizeCode(code: String) = report { authorizeCode = code }

        override fun onAuthorizeError(error: String) = report { authorizeError = error }
    }

    override fun onCreate() {
        super.onCreate()

        notifications = Notifications(this)
    }

    override fun onDestroy() {
        super.onDestroy()

        cancel()
        request = null

        Log.d(TAG, "Exiting")
    }

    override fun onBind(intent: Intent?): IBinder = ServiceBinder()

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        Log.d(TAG, "Received intent: $intent")

        lastStartId = startId

        when (intent?.action) {
            ACTION_START -> start(intent.getStringExtra(EXTRA_CMD)!!)
            ACTION_CANCEL -> {
                cancel()
                stopIfIdle()
            }
            else -> Log.w(TAG, "Ignoring unrecognized intent: $intent")
        }

        return START_NOT_STICKY
    }

    private fun start(cmd: String) {
        // Android requires this for every start request, even if there is nothing to do.
        val notification = notifications.createAuthorizeNotification()
        val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }

        ServiceCompat.startForeground(this, Notifications.ID_AUTHORIZE, notification, type)

        // The dialog asks again when it's recreated, for example, after rotating the screen.
        val isCurrent = cmd == lastCmd && synchronized(listeners) {
            request?.cancelled == false || authorizeCode != null || authorizeError != null
        }
        if (isCurrent) {
            Log.d(TAG, "Authorization is already in progress")
            stopIfIdle()
            return
        }

        cancel()

        lastCmd = cmd
        request = Request(cmd).apply { start() }
    }

    /** This does not block. The request's thread does the work. */
    private fun cancel() {
        synchronized(listeners) {
            request?.cancelled = true
            clearResult()
        }
    }

    /** Must be called on the main thread. */
    private fun clearResult() {
        lastCmd = null

        synchronized(listeners) {
            authorizeUrl = null
            authorizeCode = null
            authorizeError = null
        }
    }

    private fun onRequestCompleted(completed: Request) {
        // It may have been replaced by a new one already.
        if (request === completed) {
            request = null
            stopIfIdle()
        }
    }

    private fun stopIfIdle() {
        if (request == null) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            // This does nothing if there is another start request that we haven't received yet.
            stopSelf(lastStartId)
        }
    }

    inner class ServiceBinder : Binder() {
        fun registerListener(listener: Authorizer.AuthorizeListener) {
            synchronized(listeners) {
                Log.d(TAG, "Registering listener: $listener")

                if (!listeners.add(listener)) {
                    Log.w(TAG, "Listener was already registered: $listener")
                }

                authorizeUrl?.let(listener::onAuthorizeUrl)
                authorizeCode?.let(listener::onAuthorizeCode)
                authorizeError?.let(listener::onAuthorizeError)
            }
        }

        /** Forget the token. This must be called once the result has been handled. */
        fun clearResult() = this@AuthorizeService.clearResult()

        fun unregisterListener(listener: Authorizer.AuthorizeListener) {
            synchronized(listeners) {
                Log.d(TAG, "Unregistering listener: $listener")

                if (!listeners.remove(listener)) {
                    Log.w(TAG, "Listener was never registered: $listener")
                }
            }
        }
    }
}
