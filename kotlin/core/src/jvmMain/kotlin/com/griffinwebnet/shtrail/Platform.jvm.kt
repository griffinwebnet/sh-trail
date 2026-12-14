package com.griffinwebnet.shtrail

import java.net.HttpURLConnection
import java.net.URI
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import kotlin.time.Duration

/**
 * The app's own certificate check for the batch request, for an endpoint whose
 * certificate no system CA signed. Null, the default, is the system's check.
 *
 * Build it from a trust manager that knows the certificate to expect, the one
 * your HTTP client already uses. A certificate it refuses is a batch not sent:
 * the events stay queued, and nothing falls back to a weaker check.
 *
 * The host name is still checked, except by an `X509ExtendedTrustManager` on
 * the desktop, which is handed the connection and decides for itself.
 */
public var TrailOptions.sslContext: SSLContext?
    get() = tls as? SSLContext
    set(value) {
        tls = value
    }

internal actual fun defaultPlatform(): Platform = JvmPlatform()

// Android and the desktop JVM both. One daemon thread: batches go up in order,
// and it never keeps a process alive that wanted to exit.
internal class JvmPlatform : Platform {
    private val worker = Executors.newSingleThreadScheduledExecutor { task ->
        Thread(task, "sh-trail").apply { isDaemon = true }
    }

    override fun after(delay: Duration, block: () -> Unit) {
        worker.schedule(block, delay.inWholeMilliseconds, TimeUnit.MILLISECONDS)
    }

    override fun post(
        url: String,
        body: String,
        headers: () -> Map<String, String>,
        tls: Any?,
        done: (Boolean) -> Unit,
    ) {
        worker.execute {
            val delivered = try {
                send(url, body, headers(), tls as? SSLContext)
            } catch (_: Throwable) {
                false
            }
            done(delivered)
        }
    }

    private fun send(url: String, body: String, headers: Map<String, String>, tls: SSLContext?): Boolean {
        val connection = URI(url).toURL().openConnection() as HttpURLConnection
        try {
            if (tls != null && connection is HttpsURLConnection) connection.sslSocketFactory = tls.socketFactory
            connection.requestMethod = "POST"
            connection.connectTimeout = 10_000
            connection.readTimeout = 10_000
            connection.doOutput = true
            for ((name, value) in headers) connection.setRequestProperty(name, value)
            connection.outputStream.use { it.write(body.encodeToByteArray()) }
            // A 5xx is a proxy with nothing behind it; keep the batch. A 4xx
            // will be a 4xx next time as well, so retrying it is just noise.
            return connection.responseCode < 500
        } finally {
            connection.disconnect()
        }
    }

    override fun onCrash(handler: (Failure) -> Unit) {
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { thread, error ->
            try {
                handler(error.toFailure(fatal = true))
                drain()
            } catch (_: Throwable) {
            }
            if (previous != null) previous.uncaughtException(thread, error) else error.printStackTrace()
        }
    }

    // Android never gets here, it kills apps rather than letting them finish.
    override fun onExit(handler: () -> Unit) {
        Runtime.getRuntime().addShutdownHook(
            Thread {
                try {
                    handler()
                    drain()
                } catch (_: Throwable) {
                }
            },
        )
    }

    // The one place this waits. The process is about to be gone, and a report
    // that dies with it is no report at all.
    private fun drain() {
        if (Thread.currentThread().name != "sh-trail") {
            worker.submit {}.get(GRACE_MS, TimeUnit.MILLISECONDS)
        }
    }

    private companion object {
        const val GRACE_MS = 1_500L
    }
}
