package com.griffinwebnet.shtrail.ktor

import com.griffinwebnet.shtrail.Trail
import com.sun.net.httpserver.HttpServer
import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.plugins.HttpRequestTimeoutException
import io.ktor.client.plugins.HttpTimeout
import io.ktor.client.request.get
import java.net.InetSocketAddress
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking

class TimeoutTest {
    private val batches = LinkedBlockingQueue<String>()
    private val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)

    private val client = HttpClient(MockEngine { awaitCancellation() }) {
        install(HttpTimeout) { requestTimeoutMillis = 200 }
        install(TrailHttp)
    }

    @BeforeTest
    fun setup() {
        server.createContext("/events") { exchange ->
            batches += exchange.requestBody.readBytes().decodeToString()
            exchange.sendResponseHeaders(204, -1)
            exchange.close()
        }
        server.start()
        Trail.init {
            endpoint = "http://127.0.0.1:${server.address.port}/events"
            captureCrashes = false
        }
    }

    @AfterTest
    fun stop() {
        Trail.init { captureCrashes = false }
        server.stop(0)
    }

    private fun sent(): String {
        Trail.step("end")
        Trail.flush()
        return batches.poll(5, TimeUnit.SECONDS).orEmpty()
    }

    @Test
    fun timeoutsAreRecorded() = runBlocking {
        assertFailsWith<HttpRequestTimeoutException> { client.get("https://api.example.com/slow") }
        val events = sent()
        assertContains(events, "/slow")
        assertContains(events, "NETWORK_UNREACHABLE")
    }

    @Test
    fun leavingTheScreenIsNot() = runBlocking {
        val request = launch { client.get("https://api.example.com/left") }
        delay(50)
        request.cancel()
        request.join()
        assertFalse("/left" in sent())
    }
}
