@file:OptIn(ExperimentalWasmJsInterop::class)

package com.griffinwebnet.shtrail

import kotlin.js.ExperimentalWasmJsInterop
import kotlin.js.js
import kotlin.time.Duration

internal actual fun defaultPlatform(): Platform = WebPlatform()

// Both flavours, js and wasmJs. No kotlinx-browser: four functions are not
// worth a dependency.
internal class WebPlatform : Platform {
    override fun after(delay: Duration, block: () -> Unit) = startTimer(delay.inWholeMilliseconds.toInt(), block)

    override fun post(
        url: String,
        body: String,
        headers: () -> Map<String, String>,
        tls: Any?,
        done: (Boolean) -> Unit,
    ) {
        // There is no other thread to read the token on.
        val all = try {
            headers()
        } catch (_: Throwable) {
            return done(false)
        }
        postJson(url, body, all["X-Trail-Session"], all["Authorization"], done)
    }

    // Never fatal, a page carries on after an error.
    override fun onCrash(handler: (Failure) -> Unit) = onPageError { name, message, stack ->
        // Chrome puts the message at the top of the stack, Firefox does not.
        handler(Failure(name, message, stack.lineSequence().filter { it.trimStart().startsWith("at ") || '@' in it }))
    }

    override fun onExit(handler: () -> Unit) = onPageHide(handler)
}

private fun startTimer(ms: Int, block: () -> Unit) {
    js("setTimeout(() => block(), ms)")
}

// keepalive lets it outlive the page, but the browser refuses anything over
// 64KB that asks for it, and would refuse it again on every retry.
private fun postJson(url: String, body: String, session: String?, authorization: String?, done: (Boolean) -> Unit) {
    js(
        """{
        const headers = { 'Content-Type': 'application/json' }
        if (session) headers['X-Trail-Session'] = session
        if (authorization) headers['Authorization'] = authorization
        new Promise((resolve) => resolve(fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: headers,
            body: body,
            keepalive: new Blob([body]).size < 60000
        }))).then((r) => r.status < 500, () => false).then((ok) => done(ok))
        }""",
    )
}

private fun onPageError(handler: (String, String, String) -> Unit) {
    js(
        """{
        if (typeof addEventListener === 'undefined') return
        const report = (e, fallback) => handler(
            String((e && e.name) || 'Error'), String((e && e.message) || fallback || ''), String((e && e.stack) || ''))
        addEventListener('error', (event) => report(event.error, event.message))
        addEventListener('unhandledrejection', (event) => report(event.reason, String(event.reason)))
        }""",
    )
}

private fun onPageHide(handler: () -> Unit) {
    js("if (typeof addEventListener !== 'undefined') addEventListener('pagehide', () => handler())")
}
