package top.poecurrency.swhelper.data

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Persists the API token as AES-GCM ciphertext. The encryption key never leaves the
 * Android Keystore, so plaintext tokens are never written to SharedPreferences.
 */
class TokenStore(context: Context) {
    private val appContext = context.applicationContext
    private val prefs: SharedPreferences =
        appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private var legacyChecked = false

    fun read(): String {
        val stored = prefs.getString(KEY_TOKEN_CIPHERTEXT, null)
        if (stored != null) {
            return decrypt(stored)
        }
        if (!legacyChecked) {
            legacyChecked = true
            val legacy = readLegacyToken()
            if (legacy.isNotBlank()) {
                // Only remove the legacy copies after the new ciphertext is safely saved.
                if (save(legacy)) {
                    clearLegacyToken()
                }
                return legacy
            }
        }
        return ""
    }

    /** Returns false when the token could not be encrypted and therefore was not saved. */
    fun save(token: String): Boolean {
        val trimmed = token.trim()
        if (trimmed.isEmpty()) {
            prefs.edit().remove(KEY_TOKEN_CIPHERTEXT).apply()
            return true
        }
        val encrypted = encrypt(trimmed) ?: return false
        prefs.edit().putString(KEY_TOKEN_CIPHERTEXT, encrypted).apply()
        return true
    }

    private fun encrypt(plainText: String): String? {
        return try {
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.ENCRYPT_MODE, getOrCreateSecretKey())
            val cipherText = cipher.doFinal(plainText.toByteArray(Charsets.UTF_8))
            val payload = ByteArray(GCM_IV_LENGTH + cipherText.size)
            System.arraycopy(cipher.iv, 0, payload, 0, GCM_IV_LENGTH)
            System.arraycopy(cipherText, 0, payload, GCM_IV_LENGTH, cipherText.size)
            Base64.encodeToString(payload, Base64.NO_WRAP)
        } catch (e: Exception) {
            null
        }
    }

    private fun decrypt(encoded: String): String {
        return try {
            val payload = Base64.decode(encoded, Base64.NO_WRAP)
            if (payload.size <= GCM_IV_LENGTH) return ""
            val iv = payload.copyOfRange(0, GCM_IV_LENGTH)
            val cipherText = payload.copyOfRange(GCM_IV_LENGTH, payload.size)
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(
                Cipher.DECRYPT_MODE,
                getOrCreateSecretKey(),
                GCMParameterSpec(GCM_TAG_BITS, iv),
            )
            String(cipher.doFinal(cipherText), Charsets.UTF_8)
        } catch (e: Exception) {
            ""
        }
    }

    private fun getOrCreateSecretKey(): SecretKey {
        val keyStore = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val existing = keyStore.getKey(KEY_ALIAS, null)
        if (existing is SecretKey) return existing

        val generator = KeyGenerator.getInstance(
            KeyProperties.KEY_ALGORITHM_AES,
            ANDROID_KEYSTORE,
        )
        generator.init(
            KeyGenParameterSpec.Builder(
                KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(KEY_SIZE_BITS)
                .build(),
        )
        return generator.generateKey()
    }

    /**
     * One-time migration from the previous storage. The old encrypted store is read through
     * EncryptedSharedPreferences; the old fallback store was plaintext. Both legacy copies
     * are cleared only after the new Keystore-backed ciphertext has been saved.
     */
    private fun readLegacyToken(): String {
        try {
            val masterKey = MasterKey.Builder(appContext)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            val encryptedLegacy = EncryptedSharedPreferences.create(
                appContext,
                LEGACY_ENCRYPTED_PREFS_NAME,
                masterKey,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
            )
            val value = encryptedLegacy.getString(LEGACY_KEY_TOKEN, "")?.trim().orEmpty()
            if (value.isNotBlank()) {
                return value
            }
        } catch (e: Exception) {
            // Legacy store unavailable; fall through to the old plaintext fallback.
        }

        val fallback = appContext.getSharedPreferences(
            LEGACY_FALLBACK_PREFS_NAME,
            Context.MODE_PRIVATE,
        )
        val fallbackToken = fallback.getString(LEGACY_KEY_TOKEN, "")?.trim().orEmpty()
        if (fallbackToken.isNotBlank()) {
            return fallbackToken
        }
        return ""
    }

    private fun clearLegacyToken() {
        try {
            val masterKey = MasterKey.Builder(appContext)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            EncryptedSharedPreferences.create(
                appContext,
                LEGACY_ENCRYPTED_PREFS_NAME,
                masterKey,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
            ).edit().clear().apply()
        } catch (e: Exception) {
            // Nothing to clear, or the legacy store is unavailable.
        }
        appContext.getSharedPreferences(LEGACY_FALLBACK_PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .clear()
            .apply()
    }

    private companion object {
        const val PREFS_NAME = "sw_helper_settings"
        const val KEY_TOKEN_CIPHERTEXT = "token_ciphertext"
        const val ANDROID_KEYSTORE = "AndroidKeyStore"
        const val KEY_ALIAS = "sw_helper_token_key_v1"
        const val TRANSFORMATION = "AES/GCM/NoPadding"
        const val GCM_IV_LENGTH = 12
        const val GCM_TAG_BITS = 128
        const val KEY_SIZE_BITS = 256

        const val LEGACY_ENCRYPTED_PREFS_NAME = "sw_helper_secure"
        const val LEGACY_FALLBACK_PREFS_NAME = "sw_helper_secure_fallback"
        const val LEGACY_KEY_TOKEN = "token"
    }
}
