package com.griffinwebnet.shtrail

import com.sun.net.httpserver.HttpServer
import java.net.InetSocketAddress
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.TimeUnit
import kotlin.test.AfterTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNotNull

class JvmPlatformTest {
    private val received = ArrayBlockingQueue<Pair<String, String?>>(10)
    private var status = 204
    private val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0).apply {
        createContext("/events") { exchange ->
            received += exchange.requestBody.reader().readText() to exchange.requestHeaders.getFirst("X-Trail-Session")
            exchange.sendResponseHeaders(status, -1)
            exchange.close()
        }
        start()
    }

    @AfterTest
    fun stop() = server.stop(0)

    private fun post(url: String): Boolean {
        val result = ArrayBlockingQueue<Boolean>(1)
        JvmPlatform().post(url, "{}", { mapOf("X-Trail-Session" to "s1") }) { result += it }
        return assertNotNull(result.poll(5, TimeUnit.SECONDS))
    }

    private val url get() = "http://127.0.0.1:${server.address.port}/events"

    @Test
    fun postsTheBodyAndHeaders() {
        assertEquals(true, post(url))
        assertEquals("{}" to "s1", received.poll(1, TimeUnit.SECONDS))
    }

    @Test
    fun keepsTheBatchWhenTheServerIsDownOrFailing() {
        status = 503
        assertEquals(false, post(url))
        server.stop(0)
        assertEquals(false, post(url))
    }

    @Test
    fun aRejectedBatchIsNotRetriedForever() {
        status = 413
        assertEquals(true, post(url))
    }
}
