/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.common

import android.util.Log
import androidx.annotation.VisibleForTesting
import com.chiller3.rsaf.R
import com.chiller3.rsaf.files.CloudStore
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.FileStore
import com.chiller3.rsaf.files.FilesException
import com.chiller3.rsaf.rclone.RcloneConfig
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.setup.SetupRules
import com.chiller3.rsaf.setup.SetupType

/** One of the clouds that contain the common folder. */
data class CommonMember(
    /** The remote that gives access to the decrypted files. */
    val remote: String,
    /** The connected account. */
    val cloud: String,
    /** The user works in this one. All others are copies of it. */
    val isMain: Boolean,
) {
    /** What the user sees as the common folder. */
    val filesDoc: String
        get() = "$remote:${CommonFolder.FILES}"

    val trashDoc: String
        get() = "$remote:${CommonFolder.TRASH}"
}

/**
 * A folder whose contents are kept in all connected clouds.
 *
 * Every cloud has a remote for it: crypt remotes with the same passwords or, for clouds that already
 * encrypt everything themselves, an alias. All information is stored in the rclone config, so it is
 * included in exported configurations.
 */
object CommonFolder {
    private val TAG = CommonFolder::class.java.simpleName

    /** The folder in the clouds. It contains the (encrypted) folders below. */
    const val FOLDER = "MesDrives"
    const val FILES = "Fichiers"
    const val TRASH = "Corbeille"

    private const val NAME = "Commun"
    private const val TYPE_CRYPT = "crypt"
    private const val TYPE_ALIAS = "alias"
    private const val RULE_ONLY = "only:"

    /** These are encrypted by the cloud's own client. */
    private val TYPES_ENCRYPTED = setOf("filen")

    /** These only give access to other remotes or don't store anything permanently. */
    @VisibleForTesting
    var ignoredTypes = setOf(
        "alias", "archive", "cache", "chunker", "combine", "compress", "crypt", "hasher", "http",
        "local", "memory", "tardigrade", "union",
    )

    private const val ERROR_DIR_NOT_FOUND = "directory not found"

    fun isMember(config: Map<String, String>): Boolean = RcloneRpc.CUSTOM_OPT_COMMON in config

    /** Changes in the copies would be lost, so they are never shown. */
    fun isInternal(config: Map<String, String>): Boolean =
        isMember(config) || config[RcloneRpc.CUSTOM_OPT_GROUP_ROLE] == RcloneRpc.COMMON_COPY

    private fun mainConfig(configs: Map<String, Map<String, String>>) =
        configs.values.find { it[RcloneRpc.CUSTOM_OPT_COMMON] == RcloneRpc.COMMON_MAIN }

    /** Whether the user has deleted the folder, but some clouds still have it. */
    fun isDeleting(configs: Map<String, Map<String, String>>): Boolean =
        mainConfig(configs)?.get(RcloneRpc.CUSTOM_OPT_COMMON_DELETING) == true.toString()

    /** Which clouds the user has chosen for the copies. Keep in sync with cloudRule in common.go. */
    private fun isChosen(rule: String, cloud: String): Boolean {
        val names = rule.substringAfter(':', "").split(',')

        return (cloud in names) == rule.startsWith(RULE_ONLY)
    }

    fun members(configs: Map<String, Map<String, String>>): List<CommonMember> = configs
        .filterValues(::isMember)
        .map { [remote, config] ->
            CommonMember(
                remote = remote,
                cloud = config["remote"].orEmpty().substringBefore(':'),
                isMain = config[RcloneRpc.CUSTOM_OPT_COMMON] == RcloneRpc.COMMON_MAIN,
            )
        }
        .sortedBy { it.cloud.lowercase() }

    /** All accounts that should contain the folder. */
    fun clouds(configs: Map<String, Map<String, String>>): List<String> {
        val main = mainConfig(configs) ?: return possibleClouds(configs)
        val rule = main[RcloneRpc.CUSTOM_OPT_COMMON_CLOUDS].orEmpty()
        val mainCloud = main["remote"].orEmpty().substringBefore(':')

        return possibleClouds(configs).filter { it == mainCloud || isChosen(rule, it) }
    }

    private fun possibleClouds(configs: Map<String, Map<String, String>>): List<String> = configs
        .filter { [remote, config] ->
            !config["type"].isNullOrEmpty()
                    && config["type"] !in ignoredTypes
                    && !isMember(config)
                    // This only exists for a moment.
                    && SetupRules.TEST_SUFFIX !in remote
        }
        // The first one is suggested for the original.
        .toList()
        .sortedWith(compareBy(
            { it.second["type"] != SetupType.KDRIVE.rcloneType },
            { it.first.lowercase() },
        ))
        .map { it.first }

    private fun isEncrypted(config: Map<String, String>) = config["type"] in TYPES_ENCRYPTED

    fun isEncrypted(cloud: String): Boolean =
        RcloneRpc.remoteConfigsRaw[cloud]?.let(::isEncrypted) ?: false

    /** Whether something that was changed is in the folder. */
    fun contains(items: Iterable<FileItem>): Boolean {
        val remotes = items.filter { CloudStore.isCloud(it) }.mapTo(hashSetOf(), CloudStore::remote)

        return remotes.isNotEmpty() && members(RcloneRpc.remoteConfigsRaw).any {
            it.isMain && it.remote in remotes
        }
    }

    /** Whether a cloud contains files of a common folder, for example from another phone. */
    fun hasFiles(cloud: String): Boolean {
        val names = listNames("$cloud:$FOLDER").orEmpty()

        return if (isEncrypted(cloud)) FILES in names else names.isNotEmpty()
    }

    fun files(member: CommonMember, name: String) =
        FileItem(CloudStore.uri(member.filesDoc), name, true)

    fun remoteName(cloud: String): String =
        SetupRules.uniqueName("$NAME-$cloud", RcloneRpc.remoteNames.asList())

    fun type(cloud: String): String = if (isEncrypted(cloud)) TYPE_ALIAS else TYPE_CRYPT

    /** The passwords are plain text and are obscured by rclone. */
    fun options(
        cloud: String,
        isMain: Boolean,
        password: String,
        password2: String,
    ): Map<String, String> = buildMap {
        put("remote", "$cloud:$FOLDER")
        put(
            RcloneRpc.CUSTOM_OPT_COMMON,
            if (isMain) RcloneRpc.COMMON_MAIN else RcloneRpc.COMMON_COPY,
        )
        if (!isMain) {
            // Changes in the copies would be lost, so don't show them to other apps.
            put(RcloneRpc.CUSTOM_OPT_HARD_BLOCKED, true.toString())
        }

        if (isEncrypted(cloud)) {
            // These are needed for clouds that are connected later.
            put(RcloneRpc.CUSTOM_OPT_COMMON_PASSWORD, RcloneRpc.obscure(password))
            put(RcloneRpc.CUSTOM_OPT_COMMON_PASSWORD2, obscureOptional(password2))
        } else {
            put("password", password)
            if (password2.isNotEmpty()) {
                put("password2", password2)
            }
        }
    }

    private fun obscureOptional(password: String) =
        if (password.isEmpty()) "" else RcloneRpc.obscure(password)

    private fun revealOptional(obscured: String?) =
        if (obscured.isNullOrEmpty()) "" else RcloneConfig.revealPassword(obscured).value

    /** List the names in a folder or return null if it does not exist. */
    fun listNames(fs: String): List<String>? = try {
        RcloneRpc.listNames(fs)
    } catch (e: Exception) {
        if (e.message?.contains(ERROR_DIR_NOT_FOUND) == true) {
            null
        } else {
            throw e
        }
    }

    /** Add a cloud that was connected after the folder was created. */
    fun addCopy(cloud: String): CommonMember {
        val configs = RcloneRpc.remoteConfigsRaw
        val existing = members(configs).firstNotNullOf { configs[it.remote] }
        val [password, password2] = if (RcloneRpc.CUSTOM_OPT_COMMON_PASSWORD in existing) {
            existing[RcloneRpc.CUSTOM_OPT_COMMON_PASSWORD] to
                    existing[RcloneRpc.CUSTOM_OPT_COMMON_PASSWORD2]
        } else {
            existing["password"] to existing["password2"]
        }

        val isEmpty = listNames("$cloud:$FOLDER").isNullOrEmpty()
        val remote = remoteName(cloud)

        RcloneRpc.createRemote(
            remote,
            type(cloud),
            options(cloud, false, revealOptional(password), revealOptional(password2)),
        )

        // Never mix files that were encrypted with different passwords. rclone skips the names that
        // it can't decrypt.
        try {
            if (!isEmpty && listNames("$remote:").isNullOrEmpty()) {
                throw FilesException(R.string.common_error_other_passwords)
            }
        } catch (e: Exception) {
            RcloneRpc.deleteRemote(remote)
            throw e
        }

        return CommonMember(remote, cloud, false)
    }

    /**
     * Account for removed accounts. This only changes the config and does not need the network.
     *
     * If the main one was removed, the user continues with the copy that is most up to date.
     */
    @Synchronized
    fun cleanUp(lastSuccess: (String) -> Long): List<CommonMember> {
        val configs = RcloneRpc.remoteConfigsRaw
        val all = members(configs)
        val members = all.filter { it.cloud in configs }

        if (members.isNotEmpty() && members.none { it.isMain }) {
            val newMain = members.maxBy { lastSuccess(it.cloud) }
            Log.w(TAG, "The main cloud was removed. Using another one.")

            RcloneRpc.setCommonMain(
                newMain.remote,
                mainConfig(configs)?.get(RcloneRpc.CUSTOM_OPT_COMMON_CLOUDS),
            )
        }
        // This also deletes the passwords if there is no cloud left.
        for (member in all - members.toSet()) {
            RcloneRpc.deleteRemote(member.remote)
        }

        return if (members.any { it.isMain } && members.size == all.size) {
            members
        } else {
            members(RcloneRpc.remoteConfigsRaw)
        }
    }

    /** Stop using the folder. The files in the clouds are not touched. */
    @Synchronized
    fun remove() {
        for (member in members(RcloneRpc.remoteConfigsRaw)) {
            RcloneRpc.deleteRemote(member.remote)
        }
    }

    /** Keep everything working when an account gets another name. */
    fun cloudRenamed(oldName: String, newName: String) {
        for ([remote, config] in RcloneRpc.remoteConfigsRaw) {
            val target = config["remote"] ?: continue
            val rule = config[RcloneRpc.CUSTOM_OPT_COMMON_CLOUDS].orEmpty()
            val names = rule.substringAfter(':', "").split(',')

            if (oldName in names) {
                val newNames = names.joinToString(",") { if (it == oldName) newName else it }
                RcloneRpc.setCommonClouds(remote, rule.substringBefore(':') + ":" + newNames)
            }

            if (target.substringBefore(':', "") == oldName) {
                RcloneRpc.setWrappedRemote(remote, newName + target.substring(oldName.length))
            }
        }
    }
}
