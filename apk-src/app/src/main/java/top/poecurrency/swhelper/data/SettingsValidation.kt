package top.poecurrency.swhelper.data

import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

object SettingsValidation {
    const val DEFAULT_BASE_URL = "https://summonerswarwiki.top:8443/swapii"
    const val DEFAULT_DURATION_SECONDS = 10
    const val MIN_DURATION_SECONDS = 1
    const val MAX_DURATION_SECONDS = 60

    fun isValidBaseUrl(raw: String): Boolean {
        val url = raw.trim().toHttpUrlOrNull() ?: return false
        return url.scheme == "http" || url.scheme == "https"
    }

    fun parseDurationSeconds(raw: String): Int? {
        return raw.trim().toIntOrNull()?.takeIf {
            it in MIN_DURATION_SECONDS..MAX_DURATION_SECONDS
        }
    }
}
