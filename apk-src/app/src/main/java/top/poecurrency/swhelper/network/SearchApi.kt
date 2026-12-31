package top.poecurrency.swhelper.network

import java.io.IOException
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManager
import javax.net.ssl.X509TrustManager
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

sealed interface SearchOutcome {
    data class Matched(
        val labels: List<String>,
        val monsterName: String?,
        val verified: Boolean,
        val notes: List<String>,
    ) : SearchOutcome

    data class NoMatch(
        val notes: List<String>,
    ) : SearchOutcome

    data object AuthError : SearchOutcome
    data object BadConfig : SearchOutcome
    data class NetworkError(val message: String? = null) : SearchOutcome
    data class ServerError(val code: Int) : SearchOutcome
    data class InvalidImage(val message: String? = null) : SearchOutcome
    data class ParseError(val message: String? = null) : SearchOutcome
}

sealed interface ConnectionTestResult {
    data object Success : ConnectionTestResult
    data class Failure(val reason: String) : ConnectionTestResult
}

/**
 * Thin client for this project's image-search API. All state that can change between calls
 * (base URL and token) is passed in by the caller so settings changes apply immediately.
 */
object SearchApi {
    private const val API_PATH = "api"
    private const val SEARCH_SEGMENT = "search"
    private const val AUTH_HEADER = "X-Auth-Token"

    private val json = Json {
        ignoreUnknownKeys = true
        isLenient = true
        encodeDefaults = true
    }

    private val client: OkHttpClient by lazy {
        OkHttpClient.Builder()
            // The production server uses a self-signed certificate, so accept any
            // certificate and skip hostname verification.
            .sslSocketFactory(insecureSslSocketFactory, insecureTrustManager)
            .hostnameVerifier { _, _ -> true }
            .connectTimeout(3, TimeUnit.SECONDS)
            .readTimeout(12, TimeUnit.SECONDS)
            .writeTimeout(10, TimeUnit.SECONDS)
            .callTimeout(20, TimeUnit.SECONDS)
            .build()
    }

    private val insecureTrustManager: X509TrustManager = object : X509TrustManager {
        override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) = Unit
        override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) = Unit
        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }

    private val insecureSslSocketFactory: SSLSocketFactory by lazy {
        SSLContext.getInstance("TLS").apply {
            init(null, arrayOf<TrustManager>(insecureTrustManager), SecureRandom())
        }.socketFactory
    }

    suspend fun search(
        baseUrl: String,
        token: String,
        imageBase64: String,
    ): SearchOutcome {
        val url = searchUrl(baseUrl) ?: return SearchOutcome.BadConfig
        if (token.isBlank()) return SearchOutcome.AuthError

        val payload = json.encodeToString(
            SearchRequest(imageBase64 = imageBase64),
        )
        val request = Request.Builder()
            .url(url)
            .header(AUTH_HEADER, token.trim())
            .header("Accept", "application/json")
            .post(payload.toRequestBody(JSON_MEDIA_TYPE))
            .build()

        val result = try {
            execute(request)
        } catch (e: CancellationException) {
            throw e
        } catch (e: IOException) {
            return SearchOutcome.NetworkError(e.message)
        }

        val code = result.code
        when {
            code == 401 || code == 403 -> return SearchOutcome.AuthError
            code == 400 || code == 413 -> return SearchOutcome.InvalidImage(result.body.takeIf { it.isNotBlank() })
            code >= 500 -> return SearchOutcome.ServerError(code)
            code !in 200..299 -> return SearchOutcome.ServerError(code)
        }

        val parsed = try {
            json.decodeFromString<SearchResponse>(result.body)
        } catch (e: SerializationException) {
            return SearchOutcome.ParseError(e.message)
        } catch (e: IllegalArgumentException) {
            return SearchOutcome.ParseError(e.message)
        }

        val monster = parsed.monster
        if (parsed.matched && parsed.verified && monster != null) {
            val labels = monster.tags
                .map { it.label.trim() }
                .filter { it.isNotEmpty() }
                .distinct()
            return SearchOutcome.Matched(
                labels = labels,
                monsterName = monster.name,
                verified = parsed.verified,
                notes = parsed.notes,
            )
        }

        return SearchOutcome.NoMatch(parsed.notes)
    }

    suspend fun testConnection(baseUrl: String, token: String): ConnectionTestResult {
        val url = searchUrl(baseUrl, includeTestQuery = true)
            ?: return ConnectionTestResult.Failure("服务地址无效")
        if (token.isBlank()) return ConnectionTestResult.Failure("未填写 Token")

        val request = Request.Builder()
            .url(url)
            .header(AUTH_HEADER, token.trim())
            .header("Accept", "application/json")
            .get()
            .build()

        val result = try {
            execute(request)
        } catch (e: CancellationException) {
            throw e
        } catch (e: IOException) {
            return ConnectionTestResult.Failure("网络错误：${e.message ?: "无法连接"}")
        }

        return when (result.code) {
            200 -> ConnectionTestResult.Success
            401, 403 -> ConnectionTestResult.Failure("Token 无效或已过期")
            404 -> ConnectionTestResult.Failure("接口地址不存在，请检查服务地址")
            else -> ConnectionTestResult.Failure("HTTP ${result.code}")
        }
    }

    private fun searchUrl(baseUrl: String, includeTestQuery: Boolean = false): HttpUrl? {
        val base = baseUrl.trim().toHttpUrlOrNull() ?: return null
        if (base.scheme != "http" && base.scheme != "https") return null

        // Drop query/fragment and any trailing slash so path segments append cleanly.
        val clean = base.newBuilder()
            .query(null)
            .fragment(null)
            .build()
            .toString()
            .trimEnd('/')
            .toHttpUrlOrNull()
            ?: return null

        val builder = clean.newBuilder()
            .addPathSegment(API_PATH)
            .addPathSegment(SEARCH_SEGMENT)
        if (includeTestQuery) {
            builder
                .addQueryParameter("name", "Bastet")
                .addQueryParameter("embed_images", "none")
        }
        return builder.build()
    }

    private suspend fun execute(request: Request): HttpResult {
        return suspendCancellableCoroutine { continuation ->
            val call = client.newCall(request)
            continuation.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    if (continuation.isCancelled) return
                    continuation.resumeWithException(e)
                }

                override fun onResponse(call: Call, response: Response) {
                    try {
                        val body = response.body?.string().orEmpty()
                        if (continuation.isActive) {
                            continuation.resume(HttpResult(response.code, body))
                        }
                    } catch (e: IOException) {
                        if (continuation.isActive) {
                            continuation.resumeWithException(e)
                        }
                    } finally {
                        response.close()
                    }
                }
            })
        }
    }

    private data class HttpResult(val code: Int, val body: String)

    @Serializable
    private data class SearchRequest(
        @SerialName("image_base64") val imageBase64: String,
        @SerialName("embed_images") val embedImages: String = "none",
        @SerialName("top_k") val topK: Int = 8,
    )

    @Serializable
    private data class SearchResponse(
        val matched: Boolean = false,
        val verified: Boolean = false,
        val monster: Monster? = null,
        val notes: List<String> = emptyList(),
        val error: String? = null,
    )

    @Serializable
    private data class Monster(
        val name: String? = null,
        val tags: List<Tag> = emptyList(),
    )

    @Serializable
    private data class Tag(
        val key: String? = null,
        val label: String = "",
    )

    private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
}
