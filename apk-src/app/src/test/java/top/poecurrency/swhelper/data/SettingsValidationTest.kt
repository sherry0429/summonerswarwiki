package top.poecurrency.swhelper.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SettingsValidationTest {
    @Test
    fun baseUrl_acceptsHttpAndHttpsWithOptionalPath() {
        assertTrue(SettingsValidation.isValidBaseUrl("https://summonerswarwiki.top:8443/swapii"))
        assertTrue(SettingsValidation.isValidBaseUrl("http://192.168.1.10:7799"))
        assertTrue(SettingsValidation.isValidBaseUrl("  https://example.com/base/  "))
    }

    @Test
    fun baseUrl_rejectsMissingSchemeAndBlank() {
        assertFalse(SettingsValidation.isValidBaseUrl(""))
        assertFalse(SettingsValidation.isValidBaseUrl("   "))
        assertFalse(SettingsValidation.isValidBaseUrl("example.com"))
        assertFalse(SettingsValidation.isValidBaseUrl("ftp://example.com"))
        assertFalse(SettingsValidation.isValidBaseUrl("https://"))
    }

    @Test
    fun duration_acceptsOnlyOneToSixtySeconds() {
        assertEquals(1, SettingsValidation.parseDurationSeconds("1"))
        assertEquals(10, SettingsValidation.parseDurationSeconds(" 10 "))
        assertEquals(60, SettingsValidation.parseDurationSeconds("60"))
        assertNull(SettingsValidation.parseDurationSeconds("0"))
        assertNull(SettingsValidation.parseDurationSeconds("61"))
        assertNull(SettingsValidation.parseDurationSeconds("-5"))
        assertNull(SettingsValidation.parseDurationSeconds("abc"))
        assertNull(SettingsValidation.parseDurationSeconds(""))
    }
}
