package top.poecurrency.swhelper.data

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey

/**
 * App-wide settings. Non-sensitive values live in normal preferences; the API token is
 * encrypted with an Android Keystore-backed key. If the keystore is unavailable we fall back
 * to normal preferences instead of crashing.
 */
class SettingsStore(context: Context) {
    private val appContext = context.applicationContext
    private val prefs: SharedPreferences =
        appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    private val securePrefs: SharedPreferences by lazy {
        try {
            val masterKey = MasterKey.Builder(appContext)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            EncryptedSharedPreferences.create(
                appContext,
                SECURE_PREFS_NAME,
                masterKey,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
            )
        } catch (e: Exception) {
            appContext.getSharedPreferences(SECURE_PREFS_FALLBACK, Context.MODE_PRIVATE)
        }
    }

    var baseUrl: String
        get() = prefs.getString(KEY_BASE_URL, SettingsValidation.DEFAULT_BASE_URL)
            ?.trim()
            ?.ifBlank { SettingsValidation.DEFAULT_BASE_URL }
            ?: SettingsValidation.DEFAULT_BASE_URL
        set(value) {
            prefs.edit().putString(KEY_BASE_URL, value.trim()).apply()
        }

    var durationSeconds: Int
        get() = prefs.getInt(KEY_DURATION, SettingsValidation.DEFAULT_DURATION_SECONDS)
            .coerceIn(
                SettingsValidation.MIN_DURATION_SECONDS,
                SettingsValidation.MAX_DURATION_SECONDS,
            )
        set(value) {
            prefs.edit().putInt(
                KEY_DURATION,
                value.coerceIn(
                    SettingsValidation.MIN_DURATION_SECONDS,
                    SettingsValidation.MAX_DURATION_SECONDS,
                ),
            ).apply()
        }

    var debugSaveArtifacts: Boolean
        get() = prefs.getBoolean(KEY_DEBUG, false)
        set(value) {
            prefs.edit().putBoolean(KEY_DEBUG, value).apply()
        }

    var token: String
        get() = securePrefs.getString(KEY_TOKEN, "")?.trim() ?: ""
        set(value) {
            securePrefs.edit().putString(KEY_TOKEN, value.trim()).apply()
        }

    var notificationRequested: Boolean
        get() = prefs.getBoolean(KEY_NOTIFICATION_REQUESTED, false)
        set(value) {
            prefs.edit().putBoolean(KEY_NOTIFICATION_REQUESTED, value).apply()
        }

    var ballX: Int
        get() = prefs.getInt(KEY_BALL_X, Int.MIN_VALUE)
        set(value) {
            prefs.edit().putInt(KEY_BALL_X, value).apply()
        }

    var ballY: Int
        get() = prefs.getInt(KEY_BALL_Y, Int.MIN_VALUE)
        set(value) {
            prefs.edit().putInt(KEY_BALL_Y, value).apply()
        }

    fun isConfigured(): Boolean {
        return token.isNotBlank() && SettingsValidation.isValidBaseUrl(baseUrl)
    }

    private companion object {
        const val PREFS_NAME = "sw_helper_settings"
        const val SECURE_PREFS_NAME = "sw_helper_secure"
        const val SECURE_PREFS_FALLBACK = "sw_helper_secure_fallback"
        const val KEY_BASE_URL = "base_url"
        const val KEY_DURATION = "duration_seconds"
        const val KEY_DEBUG = "debug_save_artifacts"
        const val KEY_TOKEN = "token"
        const val KEY_NOTIFICATION_REQUESTED = "notification_requested"
        const val KEY_BALL_X = "ball_x"
        const val KEY_BALL_Y = "ball_y"
    }
}
