package com.griffinwebnet.shtrail

import kotlin.random.Random
import kotlin.time.Duration

/** The things the standard library cannot do portably. */
internal interface Platform {
    /** Run [block] once after [delay], off the caller's thread. */
    fun after(delay: Duration, block: () -> Unit)

    /**
     * POST [body] off the caller's thread. [headers] is evaluated there too,
     * since it may read a token from storage. [done] gets false when the batch
     * did not arrive and should be kept.
     */
    fun post(url: String, body: String, headers: () -> Map<String, String>, done: (Boolean) -> Unit)

    /** Call [handler] on an uncaught exception, then let the app die as it would have. */
    fun onCrash(handler: (Throwable) -> Unit)

    /** Call [handler] when the app is quitting of its own accord. */
    fun onExit(handler: () -> Unit)
}

internal expect fun defaultPlatform(): Platform

// Correlation needs ids that are unique within a log retention window, not
// unguessable ones.
internal fun randomHex(bytes: Int): String =
    Random.nextBytes(bytes).joinToString("") { (it.toInt() and 0xff).toString(16).padStart(2, '0') }
