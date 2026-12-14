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
     * did not arrive and should be kept. [tls] is the app's own certificate
     * check in whatever form the platform has one, null for the system's.
     */
    fun post(url: String, body: String, headers: () -> Map<String, String>, tls: Any?, done: (Boolean) -> Unit)

    /** Call [handler] on an uncaught exception, then let happen what would have happened. */
    fun onCrash(handler: (Failure) -> Unit)

    /** Call [handler] when the app is quitting of its own accord. */
    fun onExit(handler: () -> Unit)
}

/** An error, wherever it came from. [fatal] if the app is going down with it. */
internal class Failure(val name: String, val message: String, val stack: Sequence<String>, val fatal: Boolean = false)

internal fun Throwable.toFailure(fatal: Boolean = false) = Failure(
    name = this::class.simpleName ?: "Error",
    message = message ?: "",
    // Native debug builds put the exception's own constructors on top.
    stack = stackTraceToString().lineSequence().drop(1).dropWhile { "#<init>" in it },
    fatal = fatal,
)

internal expect fun defaultPlatform(): Platform

// Correlation needs ids that are unique within a log retention window, not
// unguessable ones.
internal fun randomHex(bytes: Int): String =
    Random.nextBytes(bytes).joinToString("") { (it.toInt() and 0xff).toString(16).padStart(2, '0') }
