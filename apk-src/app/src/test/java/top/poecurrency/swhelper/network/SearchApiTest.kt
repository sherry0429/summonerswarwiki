package top.poecurrency.swhelper.network

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class SearchApiTest {
    private lateinit var server: MockWebServer

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun search_postsImageAndReadsLabels() = runBlocking {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "matched": true,
                  "verified": true,
                  "monster": {
                    "name": "Rahul",
                    "tags": [
                      {"key": "aoe_strip", "label": "群体清除"},
                      {"key": "hp_damage", "label": "体力输出手"},
                      {"key": "aoe_strip", "label": "群体清除"}
                    ]
                  },
                  "notes": []
                }
                """.trimIndent(),
            ),
        )
        val baseUrl = server.url("/swapii/").toString()
        val outcome = SearchApi.search(
            baseUrl = baseUrl,
            token = "secret-token",
            imageBase64 = "data:image/png;base64,AAAA",
        )

        assertTrue(outcome is SearchOutcome.Matched)
        outcome as SearchOutcome.Matched
        assertEquals(listOf("群体清除", "体力输出手"), outcome.labels)
        assertEquals("Rahul", outcome.monsterName)

        val request = server.takeRequest()
        assertEquals("POST", request.method)
        assertEquals("/swapii/api/search", request.requestUrl?.encodedPath)
        assertEquals("secret-token", request.getHeader("X-Auth-Token"))
        val body = Json.parseToJsonElement(request.body.readUtf8()).jsonObject
        assertEquals("data:image/png;base64,AAAA", body["image_base64"]?.jsonPrimitive?.content)
        assertEquals("none", body["embed_images"]?.jsonPrimitive?.content)
        assertEquals("8", body["top_k"]?.jsonPrimitive?.content)
    }

    @Test
    fun search_authFailureIsReported() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"matched":false,"error":"unauthorized"}"""))
        val outcome = SearchApi.search(
            baseUrl = server.url("/swapii").toString(),
            token = "bad",
            imageBase64 = "data:image/png;base64,AAAA",
        )
        assertEquals(SearchOutcome.AuthError, outcome)
    }

    @Test
    fun search_noMatchKeepsNotes() = runBlocking {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"matched":false,"verified":false,"notes":["未通过图标结构校验，可能不是目标魔灵图标"]}""",
            ),
        )
        val outcome = SearchApi.search(
            baseUrl = server.url("/swapii").toString(),
            token = "token",
            imageBase64 = "data:image/png;base64,AAAA",
        )
        assertTrue(outcome is SearchOutcome.NoMatch)
        assertTrue((outcome as SearchOutcome.NoMatch).notes.isNotEmpty())
    }

    @Test
    fun testConnection_usesGetAndReturnsSuccess() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(200).setBody("""{"matched":true}"""))
        val result = SearchApi.testConnection(server.url("/swapii").toString(), "secret")
        assertEquals(ConnectionTestResult.Success, result)

        val request = server.takeRequest()
        assertEquals("GET", request.method)
        assertEquals("/swapii/api/search", request.requestUrl?.encodedPath)
        assertEquals("Bastet", request.requestUrl?.queryParameter("name"))
        assertEquals("none", request.requestUrl?.queryParameter("embed_images"))
        assertEquals("secret", request.getHeader("X-Auth-Token"))
        assertNotNull(request.getHeader("Accept"))
    }

    @Test
    fun testConnection_authFailureGivesReason() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(401).setBody("{}"))
        val result = SearchApi.testConnection(server.url("/swapii").toString(), "bad")
        assertTrue(result is ConnectionTestResult.Failure)
        assertTrue((result as ConnectionTestResult.Failure).reason.contains("Token"))
    }
}
