package com.griffinwebnet.shtrail.ktor

import com.griffinwebnet.shtrail.Trail
import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.respond
import io.ktor.client.request.get
import io.ktor.http.Headers
import io.ktor.http.HttpStatusCode
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertNull
import kotlinx.coroutines.test.runTest

class TrailHttpTest {
    private val seen = mutableListOf<Headers>()

    private fun client(fail: Boolean = false) = HttpClient(
        MockEngine { request ->
            seen += request.headers
            if (fail) error("refused")
            respond("", HttpStatusCode.OK)
        },
    ) { install(TrailHttp) }

    @BeforeTest
    fun setup() {
        Trail.init {
            ignorePaths = listOf("/health")
            captureCrashes = false
        }
    }

    @Test
    fun requestsCarryThePressThatCausedThem() = runTest {
        val press = Trail.startInteraction()
        client().get("https://api.example.com/things")
        client().get("https://api.example.com/other")
        assertEquals(listOf<String?>(press, press), seen.map { it["traceparent"] })
        assertEquals(Trail.session, seen.first()["X-Trail-Session"])
    }

    @Test
    fun ignoredPathsAreUntouched() = runTest {
        client().get("https://api.example.com/health")
        assertNull(seen.single()["traceparent"])
    }

    @Test
    fun failuresStillReachTheCaller() = runTest {
        assertFailsWith<IllegalStateException> { client(fail = true).get("https://api.example.com/things") }
    }
}
