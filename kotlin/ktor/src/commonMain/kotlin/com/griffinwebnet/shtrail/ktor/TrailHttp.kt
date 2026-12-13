package com.griffinwebnet.shtrail.ktor

import com.griffinwebnet.shtrail.Trail
import io.ktor.client.plugins.HttpRequestTimeoutException
import io.ktor.client.plugins.api.ClientPlugin
import io.ktor.client.plugins.api.Send
import io.ktor.client.plugins.api.createClientPlugin
import kotlin.coroutines.cancellation.CancellationException
import kotlin.time.TimeSource

/**
 * Correlates every request a Ktor client makes.
 *
 * ```
 * val client = HttpClient { install(TrailHttp) }
 * ```
 *
 * There is no global to wrap the way the browser half wraps `fetch`, so this
 * goes on each client. `shtrail-check --kotlin` finds the ones without it.
 */
public val TrailHttp: ClientPlugin<Unit> = createClientPlugin("TrailHttp") {
    on(Send) { request ->
        val url = request.url.buildString()
        if (Trail.ignores(url)) return@on proceed(request)

        val traceparent = Trail.currentTraceparent()
        request.headers["traceparent"] = traceparent
        request.headers["X-Trail-Session"] = Trail.session
        val method = request.method.value
        val started = TimeSource.Monotonic.markNow()

        try {
            proceed(request).also {
                Trail.request(method, url, it.response.status.value, started.elapsedNow(), traceparent)
            }
        } catch (e: CancellationException) {
            // Somebody left the screen. That is not a network failure. Ktor
            // cancels a request that timed out too, and that one is.
            e.timeout()?.let { Trail.request(method, url, 0, started.elapsedNow(), traceparent, it) }
            throw e
        } catch (e: Throwable) {
            Trail.request(method, url, 0, started.elapsedNow(), traceparent, e)
            throw e
        }
    }
}

private fun Throwable.timeout(): Throwable? =
    generateSequence(this) { it.cause }.take(8).firstOrNull { it is HttpRequestTimeoutException }
