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
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.LocaleList
import android.os.ParcelFileDescriptor
import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.chiller3.rsaf.common.CommonFolder
import com.chiller3.rsaf.common.CommonSync
import com.chiller3.rsaf.files.CloudStore
import com.chiller3.rsaf.files.Conflict
import com.chiller3.rsaf.files.CreationDates
import com.chiller3.rsaf.files.FileItem
import com.chiller3.rsaf.files.FileOrder
import com.chiller3.rsaf.files.FileSearch
import com.chiller3.rsaf.files.FileSort
import com.chiller3.rsaf.files.FileStore
import com.chiller3.rsaf.files.FileTransfer
import com.chiller3.rsaf.files.FilesActivity
import com.chiller3.rsaf.files.Origin
import com.chiller3.rsaf.files.PhoneAccess
import com.chiller3.rsaf.files.PhoneStore
import com.chiller3.rsaf.files.TransferRequest
import com.chiller3.rsaf.files.TransferResult
import com.chiller3.rsaf.files.sortFiles
import com.chiller3.rsaf.rclone.RcloneRpc
import com.chiller3.rsaf.setup.SetupActivity
import com.chiller3.rsaf.setup.SetupRules
import com.chiller3.rsaf.setup.SetupType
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
        private const val VAULT = "Archives secrètes"
        private const val SECOND_CLOUD = "Mon Google Drive"
        private const val THIRD_CLOUD = "Zone de secours"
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
        // This is about the interface that only exists on Android, unlike SharedTest.
        Preferences(appContext).classicFiles = true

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
        Preferences(appContext).classicFiles = false

        RcloneRpc.deleteRemote(VAULT)
        if (CLOUD in RcloneRpc.remoteNames) {
            RcloneRpc.deleteRemote(CLOUD)
        }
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
    fun sourcesWithTheSameName() {
        // Search results can be in different folders.
        for (dir in listOf("A", "B")) {
            File(phoneDir, "$dir/sous").mkdirs()
            File(phoneDir, "$dir/a.txt").writeText(dir)
        }
        File(cloudDir, "a.txt").writeText("old")
        val parents = listOf(child(phone, "A"), child(phone, "B"))

        val result = FileTransfer(appContext, TransferRequest(
            sources = parents.map { child(it, "a.txt") } + parents.map { child(it, "sous") },
            sourceParents = parents.toSet(),
            target = cloud,
            move = true,
            conflict = Conflict.REPLACE,
        )).run()
        assertSuccess(2, result)
        assertEquals("A", File(cloudDir, "a.txt").readText())
        assertEquals("B", File(cloudDir, "a (1).txt").readText())
        assertEquals(listOf("Coffre", "a (1).txt", "a.txt", "sous", "sous (1)"), names(cloud))

        val file = child(cloud, "a.txt")
        assertTrue(file.isInside(cloud))
        assertFalse(cloud.isInside(cloud))
        assertFalse(child(cloud, "sous (1)").isInside(child(cloud, "sous")))
        assertTrue(child(phone, "A").isInside(phone))
        assertFalse(file.isInside(phone))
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

    /** Clouds that are not real have to be allowed first. */
    private fun useCommonFolder(create: Boolean = true, block: () -> Unit) {
        val ignoredTypes = CommonFolder.ignoredTypes
        val prefs = Preferences(appContext)
        val secondDir = File(cloudDir, "second").apply { mkdirs() }

        CommonFolder.ignoredTypes = ignoredTypes - "alias"
        prefs.resetCommon()
        RcloneRpc.createRemote(SECOND_CLOUD, "alias", mapOf("remote" to secondDir.toString()))
        try {
            if (create) {
                RcloneRpc.createRemote(
                    CommonFolder.remoteName(CLOUD),
                    CommonFolder.type(CLOUD),
                    CommonFolder.options(CLOUD, true, "password", "password2"),
                )
                RcloneRpc.mkdir("${main().remote}:${CommonFolder.FILES}")
            }
            block()
        } finally {
            CommonSync.cancel()
            CommonFolder.remove()
            for (cloud in listOf(SECOND_CLOUD, THIRD_CLOUD)) {
                if (cloud in RcloneRpc.remoteNames) {
                    RcloneRpc.deleteRemote(cloud)
                }
            }
            prefs.resetCommon()
            CommonFolder.ignoredTypes = ignoredTypes
        }
    }

    private fun members() = CommonFolder.members(RcloneRpc.remoteConfigsRaw)

    private fun main() = members().first { it.isMain }

    /** Update the copies, no matter whether the app is already doing that too. */
    private fun syncCommon() {
        repeat(100) {
            if (CommonSync.run(appContext)) {
                return
            }
            Thread.sleep(200)
        }
        throw AssertionError("Not up to date: ${CommonSync.load(appContext)}")
    }

    @Test
    fun commonFolderIsInAllClouds() = useCommonFolder {
        val original = CommonFolder.files(main(), "Commun")
        File(phoneDir, "a.txt").writeText("a")
        assertSuccess(1, transfer(child(phone, "a.txt"), phone, original))

        // The second cloud was connected later and gets everything automatically.
        assertEquals(1, members().size)
        syncCommon()
        assertEquals(setOf(CLOUD, SECOND_CLOUD), members().map { it.cloud }.toSet())
        val copy = CommonFolder.files(members().first { !it.isMain }, "Copie")
        assertEquals(listOf("a.txt"), names(copy))
        assertFalse(cloudDir.walk().any { it.name == "a.txt" })
        assertTrue(CommonSync.load(appContext).all { it.error == null && it.lastSuccess > 0 })

        // Changes arrive there too, and deleted files are kept for some time.
        CloudStore.delete(child(original, "a.txt"))
        CloudStore.createDir(original, "Dossier")
        syncCommon()
        assertEquals(listOf("Dossier"), names(copy))
        val trash = FileItem(CloudStore.uri(members().first { !it.isMain }.trashDoc), "", true)
        assertEquals(listOf("a.txt"), names(list(trash).single()))

        // The copy is still there after removing the account with the original.
        CloudStore.createDir(original, "Autre")
        syncCommon()
        RcloneRpc.deleteRemote(CLOUD)
        val left = CommonFolder.cleanUp(Preferences(appContext)::getCommonLastSuccess)
        assertEquals(listOf(SECOND_CLOUD), left.filter { it.isMain }.map { it.cloud })
        assertEquals(listOf("Autre", "Dossier"), names(CommonFolder.files(left.single(), "")))

        // Connecting it again must not lose anything.
        CloudStore.delete(child(CommonFolder.files(left.single(), ""), "Autre"))
        RcloneRpc.createRemote(CLOUD, "alias", mapOf("remote" to cloudDir.toString()))
        syncCommon()
        assertEquals(listOf("Autre", "Dossier"), names(CommonFolder.files(main(), "")))

        // What only exists in the last cloud must arrive in all other ones at once.
        val thirdDir = File(cloudDir, "third")
        File(cloudDir, CommonFolder.FOLDER).copyRecursively(File(thirdDir, CommonFolder.FOLDER))
        CloudStore.delete(child(CommonFolder.files(main(), ""), "Autre"))
        syncCommon()
        RcloneRpc.createRemote(THIRD_CLOUD, "alias", mapOf("remote" to thirdDir.toString()))
        syncCommon()
        assertEquals(3, members().size)
        for (member in members()) {
            assertEquals(listOf("Autre", "Dossier"), names(CommonFolder.files(member, "")))
        }
    }

    @Test
    fun useCommonPage() = useCommonFolder {
        val localeManager = appContext.getSystemService(LocaleManager::class.java)
        localeManager.applicationLocales = LocaleList.forLanguageTags("fr")
        try {
            val original = CommonFolder.files(main(), "Commun")
            File(phoneDir, "Passeport.txt").writeText("texte")
            assertSuccess(1, transfer(child(phone, "Passeport.txt"), phone, original))

            // This is what the user sees first.
            appContext.startActivity(
                Intent(appContext, FilesActivity::class.java).addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
            waitFor("Passeport.txt")
            val done = frenchContext.resources
                .getQuantityString(R.plurals.common_status_done, 2, 2)
            waitFor(done)
            screenshot("10-commun")
            assertEquals(2, members().size)

            click(done)
            waitFor(string(R.string.common_sync_now))
            screenshot("11-copies")
            click(string(R.string.files_action_close))

            // A change is copied without doing anything else.
            longClick("Passeport.txt")
            click(string(R.string.files_action_delete))
            click(string(R.string.files_action_delete))
            waitUntilGone("Passeport.txt")
            val copy = CommonFolder.files(members().first { !it.isMain }, "Copie")
            repeat(100) {
                if (names(copy).isNotEmpty()) {
                    Thread.sleep(200)
                }
            }
            assertEquals(emptyList<String>(), names(copy))
        } finally {
            localeManager.applicationLocales = LocaleList.getEmptyLocaleList()
        }
    }

    private fun enterText(fields: List<String>) {
        val editable = nodes().filter { it.isEditable }
        assertEquals(fields.size, editable.size)

        for ([node, text] in editable.zip(fields)) {
            assertTrue(node.performAction(
                AccessibilityNodeInfo.ACTION_SET_TEXT,
                Bundle().apply {
                    putCharSequence(
                        AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
                },
            ))
        }
        Thread.sleep(500)
    }

    /** Like [click], but for what may not fit on the screen. */
    private fun scrollAndClick(text: String) {
        repeat(20) {
            if (nodes().any { it.text?.toString() == text }) {
                click(text)
                return
            }
            nodes().filter { it.isScrollable }
                .forEach { it.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD) }
            Thread.sleep(300)
        }

        throw AssertionError("'$text' not found in ${nodes().mapNotNull { it.text }}")
    }

    private fun startCommonSetup() = appContext.startActivity(
        SetupActivity.createIntent(appContext, SetupType.COMMON).addFlags(
            Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))

    @Test
    fun createCommonFolder() = useCommonFolder(create = false) {
        val localeManager = appContext.getSystemService(LocaleManager::class.java)
        localeManager.applicationLocales = LocaleList.forLanguageTags("fr")
        try {
            startCommonSetup()
            waitFor(string(R.string.common_choose_main))
            scrollAndClick(string(R.string.dialog_action_next))

            waitFor(string(R.string.setup_vault_warning))
            val passwords = nodes().mapNotNull { it.text?.toString() }
                .filter { it.length == SetupRules.PASSWORD_LENGTH && ' ' !in it }
            assertEquals(2, passwords.size)
            scrollAndClick(string(R.string.setup_vault_understood))
            scrollAndClick(string(R.string.dialog_action_next))

            waitFor(string(R.string.setup_vault_create))
            enterText(passwords.map { it.takeLast(SetupRules.CONFIRM_LENGTH) })
            click(string(R.string.setup_vault_create))
            waitFor(string(R.string.common_done_title))
            click(string(R.string.setup_done_open))
            waitFor(string(R.string.files_empty))
            syncCommon()
            assertEquals(2, members().size)

            // The files are found again after removing everything from the app.
            File(phoneDir, "a.txt").writeText("a")
            assertSuccess(1, transfer(
                child(phone, "a.txt"), phone, CommonFolder.files(main(), "Commun")))
            syncCommon()
            CommonFolder.remove()

            startCommonSetup()
            waitFor(string(R.string.common_choose_main))
            scrollAndClick(string(R.string.dialog_action_next))
            waitFor(string(R.string.setup_vault_existing_desc))
            enterText(listOf("wrong", "wrong"))
            click(string(R.string.setup_connect))
            waitFor(string(R.string.setup_vault_error_wrong))
            assertEquals(emptyList<Any>(), members())

            enterText(passwords)
            click(string(R.string.setup_connect))
            waitFor(string(R.string.common_done_title))
            click(string(R.string.setup_done_open))
            waitFor("a.txt")
        } finally {
            localeManager.applicationLocales = LocaleList.getEmptyLocaleList()
        }
    }

    @Test
    fun sortedFiles() {
        fun item(name: String, isDir: Boolean = false, size: Long = -1, modified: Long = 0) =
            FileItem(CloudStore.uri("$CLOUD:$name"), name, isDir, size, modified)

        val items = listOf(
            item("Photo 10.jpg", size = 5, modified = 30),
            item("photo 2.JPG", size = 7, modified = 10),
            item("Été", isDir = true, modified = 20),
            item("étude.pdf", size = 6),
            item(".caché", size = 1, modified = 1),
        )
        val created = mapOf(items[1].uri to 40L)
        fun sorted(order: FileOrder) = sortFiles(items, order, false, created).map { it.name }

        assertEquals(
            listOf("Été", "étude.pdf", "photo 2.JPG", "Photo 10.jpg"),
            sorted(FileOrder()),
        )
        assertEquals(
            listOf("Photo 10.jpg", "photo 2.JPG", "étude.pdf", "Été"),
            sorted(FileOrder(descending = true, dirsFirst = false)),
        )
        assertEquals(
            listOf("Photo 10.jpg", "Été", "photo 2.JPG", "étude.pdf"),
            sorted(FileOrder(FileSort.DATE, dirsFirst = false)),
        )
        // What is unknown is always last.
        assertEquals(
            listOf("photo 2.JPG", "Été", "Photo 10.jpg", "étude.pdf"),
            sorted(FileOrder(FileSort.DATE, descending = false, dirsFirst = false)),
        )
        assertEquals(
            listOf("photo 2.JPG", "Photo 10.jpg", "Été", "étude.pdf"),
            sorted(FileOrder(FileSort.CREATED, dirsFirst = false)),
        )
        assertEquals(
            listOf("Été", "photo 2.JPG", "étude.pdf", "Photo 10.jpg"),
            sorted(FileOrder(FileSort.SIZE)),
        )
        assertEquals(
            listOf("Été", "photo 2.JPG", "Photo 10.jpg", "étude.pdf"),
            sorted(FileOrder(FileSort.TYPE)),
        )
    }

    @Test
    fun creationDates() {
        val before = System.currentTimeMillis() - 60_000
        // These characters have a meaning in databases.
        val dir = File(phoneDir, "100%_a").apply { mkdirs() }
        val file = File(dir, "a.txt").apply { writeText("a") }
        // The date of the last change is something else.
        file.setLastModified(1_500_000_000_000)
        File(phoneDir, "100 b").mkdirs()
        File(phoneDir, "100 b/b.txt").writeText("b")

        var dates = emptyMap<Uri, Long>()
        repeat(50) {
            if (dates.isEmpty()) {
                MediaScannerConnection.scanFile(appContext, arrayOf(file.path), null, null)
                Thread.sleep(200)
                dates = CreationDates.list(appContext, PhoneStore.item(dir))
            }
        }
        assertEquals(setOf(PhoneStore.item(file).uri), dates.keys)
        assertTrue(dates.values.single() > before)

        // This only has to work for real clouds.
        assertEquals(emptyMap<Uri, Long>(), CreationDates.list(appContext, cloud))
    }

    @Test
    fun searchInAllPlaces() {
        File(phoneDir, "Vacances/Été 2024").mkdirs()
        File(phoneDir, "Vacances/Été 2024/plage.txt").writeText("a")
        File(cloudDir, "Plages").mkdirs()
        File(phoneDir, "plage secrète.txt").writeText("b")
        assertSuccess(1, transfer(child(phone, "plage secrète.txt"), phone, vault, move = true))

        val search = FileSearch(appContext, listOf(phone, cloud, vault), setOf("$CLOUD:Coffre"))
        try {
            search.places.forEach(search::load)
            fun find(query: String) = search.find(query, false)
                .let { result -> result.items.map { it.name to result.origins[it.uri]!! } }
                .sortedBy { it.first }

            val expected = listOf(
                "Plages" to Origin(cloud, cloud, ""),
                "plage secrète.txt" to Origin(vault, vault, ""),
                "plage.txt" to Origin(
                    child(child(phone, "Vacances"), "Été 2024").copy(modified = 0),
                    phone,
                    "Vacances/Été 2024",
                ),
            )
            assertEquals(expected, find("PLÂGE"))
            assertEquals(3, search.find("plage", false).total)
            // Every found file can be used like all other files.
            val found = search.find("plage.txt", false).items.single()
            assertEquals(child(child(child(phone, "Vacances"), "Été 2024"), "plage.txt"), found)

            // Renamed folders keep their contents.
            val dir = search.find("vacances", false)
            val renamed = PhoneStore.rename(dir.items.single(), "Voyages")
            search.rename(dir.items.single(), renamed, dir.origins.values.single())
            assertEquals("Voyages/Été 2024", find("plage.txt").single().second.folder)
            assertEquals(emptyList<Any>(), find("vacances"))

            search.remove(child(cloud, "Plages"))
            assertEquals(2, find("plage").size)
        } finally {
            search.close()
        }
    }

    @Test
    fun useSearch() {
        val localeManager = appContext.getSystemService(LocaleManager::class.java)
        localeManager.applicationLocales = LocaleList.forLanguageTags("fr")
        val prefs = Preferences(appContext)
        val order = prefs.filesOrder

        try {
            File(cloudDir, "Factures/2025").mkdirs()
            File(cloudDir, "Factures/2025/Électricité 2.txt").writeText("Deux")
            File(cloudDir, "Factures/2025/Électricité 10.txt").writeText("Dix, plus long")
            File(phoneDir, "Relevé électricité.txt").writeText("Relevé")

            appContext.startActivity(
                Intent(appContext, FilesActivity::class.java).addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
            // The folders of the phone may cover the ones of the cloud.
            waitFor(VAULT)

            // Search everywhere.
            click(string(R.string.files_search))
            waitFor(string(R.string.files_search_start))
            enterText(listOf("electricite"))
            waitFor("Relevé électricité.txt")
            waitFor("Électricité 2.txt")
            waitFor("Factures/2025")
            screenshot("12-recherche")

            // Go to the folder and back to the results.
            longClick("Électricité 2.txt")
            click(string(R.string.files_action_more))
            click(string(R.string.files_action_show_parent))
            waitUntilGone("Relevé électricité.txt")
            waitFor("Électricité 10.txt")

            // Sort in there.
            click(frenchContext.getString(R.string.files_sort_desc,
                string(R.string.files_sort_name), string(R.string.files_sort_az)))
            click(string(R.string.files_sort_size))
            screenshot("13-tri")
            click(frenchContext.getString(android.R.string.ok))
            waitFor(frenchContext.getString(R.string.files_sort_desc,
                string(R.string.files_sort_size), string(R.string.files_sort_largest)))
            waitForOrder("Électricité 10.txt", "Électricité 2.txt")

            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
            waitFor("Relevé électricité.txt")
            waitFor("Électricité 2.txt")

            // Delete a result.
            longClick("Électricité 2.txt")
            click(string(R.string.files_action_delete))
            click(string(R.string.files_action_delete))
            waitUntilGone("Électricité 2.txt")
            waitFor("Relevé électricité.txt")
            assertFalse(File(cloudDir, "Factures/2025/Électricité 2.txt").exists())

            // Search in a single cloud.
            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
            clickTab(CLOUD)
            waitFor("Factures")
            click(string(R.string.files_search))
            waitFor(string(R.string.files_search_start))
            enterText(listOf("elec"))
            waitFor("Électricité 10.txt")
            waitUntilGone("Relevé électricité.txt")
            screenshot("14-recherche-dossier")
            click(string(R.string.files_search_everywhere))
            waitFor("Relevé électricité.txt")
        } finally {
            prefs.filesOrder = order
            localeManager.applicationLocales = LocaleList.getEmptyLocaleList()
        }
    }

    // Everything below uses the app like a user does.

    private fun waitForOrder(vararg names: String) {
        var shown = emptyList<String>()
        repeat(50) {
            shown = nodes().mapNotNull { it.text?.toString() }.filter { it in names }
            if (shown == names.toList()) {
                return
            }
            Thread.sleep(200)
        }

        throw AssertionError("Wrong order: $shown")
    }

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
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                // What is known about the screen may be old.
                instrumentation.uiAutomation.clearCache()
            }
        }

        screenshot("0-erreur")
        throw AssertionError("Action not possible: $text")
    }

    private fun click(text: String) = perform(text, AccessibilityNodeInfo.ACTION_CLICK)

    private fun clickTab(name: String) {
        val description = frenchContext.getString(R.string.files_tab_desc, name)
        val anyTab = frenchContext.getString(R.string.files_tab_desc, "")
        val forward = AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_FORWARD
        val backward = AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_BACKWARD

        // Look at all tabs on the right and then go back to the ones on the left.
        for (scroll in List(10) { forward } + List(20) { backward }) {
            fun isVisible() = nodes().any { it.contentDescription?.toString() == description }
            if (isVisible()) {
                // The tabs may still be moving, for example because another one was added.
                Thread.sleep(500)
                if (isVisible()) {
                    click(description)
                    return
                }
            }

            var node = nodes().find { it.contentDescription?.startsWith(anyTab) == true }
            while (node != null && scroll !in node.actionList) {
                node = node.parent
            }
            node?.performAction(scroll.id)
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
            File(cloudDir, "Achats").mkdirs()

            appContext.startActivity(
                Intent(appContext, FilesActivity::class.java).addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
            // The files of the phone, the cloud, and the encrypted folder are visible right away.
            waitFor("Android")
            waitFor("Achats")
            waitFor(VAULT)
            screenshot("1-accueil")

            clickTab(CLOUD)
            waitUntilGone("Android")
            waitFor("Achats")
            // What is encrypted is only shown decrypted.
            waitUntilGone("Coffre")
            screenshot("2-cloud")

            click(string(R.string.files_action_settings))
            waitFor(string(R.string.pref_header_setup))
            screenshot("3-parametres")
            instrumentation.uiAutomation
                .performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
            waitFor("Achats")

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
            waitFor("Achats")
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
