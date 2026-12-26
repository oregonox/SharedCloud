/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** These run on the computer and do not need an emulator. */
class FileRulesTest {
    @Test
    fun names() {
        assertEquals("txt", FileRules.extension("a.b.TXT"))
        assertEquals("", FileRules.extension(".hidden"))
        assertEquals("", FileRules.extension("none"))

        assertTrue(FileRules.isValidName("What? 10:30.txt"))
        for (name in arrayOf("", " ", " a", "a ", ".", "..", "a/b", "a\nb")) {
            assertFalse(name, FileRules.isValidName(name))
        }
        assertFalse(FileRules.isValidLocalName("What? 10:30.txt"))

        assertEquals("What_ 10_30.txt", FileRules.toLocalName("What? 10:30.txt"))
        assertEquals("Été.txt", FileRules.toLocalName("Été.txt"))
        assertTrue(FileRules.isTempName(FileRules.tempName("id")))
        assertFalse(FileRules.isTempName("movie.part"))
    }

    @Test
    fun uniqueNames() {
        val existing = setOf("a.txt", "a (1).txt", "dir.d", ".hidden")
        fun unique(name: String, isDir: Boolean) =
            FileRules.uniqueName(name, isDir) { it in existing }

        assertEquals("b.txt", unique("b.txt", false))
        assertEquals("a (2).txt", unique("a.txt", false))
        assertEquals("dir.d (1)", unique("dir.d", true))
        assertEquals(".hidden (1)", unique(".hidden", false))
    }

    @Test
    fun textEncodings() {
        assertEquals("été", TextLoader.decode("été".toByteArray()))
        assertEquals("été", TextLoader.decode("\uFEFFété".toByteArray()))
        assertEquals("été", TextLoader.decode("été".toByteArray(charset("windows-1252"))))
    }
}
