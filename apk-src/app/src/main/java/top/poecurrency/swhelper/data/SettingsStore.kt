package top.poecurrency.swhelper.data

import android.content.Context
import android.content.SharedPreferences

/**
 * App-wide settings. Non-sensitive values live in normal preferences; the API token is
 * stored separately as Android Keystore-backed ciphertext and never written in plaintext.
 */
class SettingsStore(context: Context) {
    private val appContext = context.applicationContext
    private val prefs: SharedPreferences =
        appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val tokenStore = TokenStore(appContext)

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

    val token: String
        get() = tokenStore.read()

    fun saveToken(value: String): Boolean = tokenStore.save(value)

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
        const val KEY_BASE_URL = "base_url"
        const val KEY_DURATION = "duration_seconds"
        const val KEY_DEBUG = "debug_save_artifacts"
        const val KEY_NOTIFICATION_REQUESTED = "notification_requested"
        const val KEY_BALL_X = "ball_x"
        const val KEY_BALL_Y = "ball_y"
    }
}
