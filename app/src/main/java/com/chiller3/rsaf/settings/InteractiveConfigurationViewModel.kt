/*
 * SPDX-FileCopyrightText: 2023-2026 Andrew Gunnerson
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.settings

import android.util.Log
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.chiller3.rsaf.extension.toSingleLineString
import com.chiller3.rsaf.rclone.RcloneRpc
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * State of the answer to the current question.
 *
 * MesDrives: This is not saveable because the answer and the authorize command may contain secrets,
 * which should not be stored in the saved instance state.
 */
class AnswerState {
    val input = TextFieldState()
    var epoch by mutableIntStateOf(0)
    var loadedKey by mutableStateOf<Pair<Int, String>?>(null)
    var authorizeCmd by mutableStateOf<String?>(null)
}

class InteractiveConfigurationViewModel : ViewModel() {
    companion object {
        private val TAG = InteractiveConfigurationViewModel::class.java.simpleName
    }

    val answerState = AnswerState()

    private var loadedOnce = false

    private lateinit var ic: RcloneRpc.InteractiveConfiguration

    private val _loading = MutableStateFlow(false)
    val loading = _loading.asStateFlow()

    private val _question = MutableStateFlow<Pair<String?, RcloneRpc.ProviderOption>?>(null)
    val question = _question.asStateFlow()

    private val _hasPrevious = MutableStateFlow(false)
    val hasPrevious = _hasPrevious.asStateFlow()

    private val _run = MutableStateFlow(true)
    val run = _run.asStateFlow()

    // Set when an RPC call fails, as opposed to rclone not accepting an answer.
    private val _failure = MutableStateFlow<String?>(null)
    val failure = _failure.asStateFlow()

    /** Must be called on the main thread. */
    private fun runInBackground(block: () -> Unit) {
        // Answering the same question twice would mess up the state.
        if (_loading.value) {
            return
        }
        _loading.update { true }
        _failure.update { null }

        viewModelScope.launch {
            try {
                withContext(Dispatchers.IO) {
                    block()
                }
            } catch (e: Exception) {
                Log.w(TAG, "Interactive configuration failed", e)
                _failure.update { e.toSingleLineString() }
            } finally {
                _loading.update { false }
            }
        }
    }

    fun init(remote: String) {
        if (loadedOnce) {
            return
        }
        loadedOnce = true

        runInBackground {
            ic = RcloneRpc.InteractiveConfiguration(remote)
            loadQuestion()
        }
    }

    fun submit(result: String?) {
        runInBackground {
            ic.submit(result)
            loadQuestion()
        }
    }

    private fun loadQuestion() {
        val question = ic.question

        _question.update { question }
        _hasPrevious.update { ic.hasPrevious }

        if (question == null) {
            _run.update { false }
        }
    }

    fun goBack() {
        runInBackground {
            ic.goBack()
            loadQuestion()
        }
    }
}
