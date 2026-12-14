@file:OptIn(ExperimentalForeignApi::class, ExperimentalNativeApi::class, BetaInteropApi::class)

package com.griffinwebnet.shtrail

import kotlin.experimental.ExperimentalNativeApi
import kotlin.time.Duration
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.seconds
import kotlinx.cinterop.BetaInteropApi
import kotlinx.cinterop.ExperimentalForeignApi
import platform.Foundation.NSHTTPURLResponse
import platform.Foundation.NSMutableURLRequest
import platform.Foundation.NSNotificationCenter
import platform.Foundation.NSProcessInfo
import platform.Foundation.NSString
import platform.Foundation.NSURL
import platform.Foundation.NSURLSession
import platform.Foundation.NSURLSessionConfiguration
import platform.Foundation.NSUTF8StringEncoding
import platform.Foundation.create
import platform.Foundation.dataTaskWithRequest
import platform.Foundation.dataUsingEncoding
import platform.Foundation.performExpiringActivityWithReason
import platform.Foundation.setHTTPBody
import platform.Foundation.setHTTPMethod
import platform.Foundation.setValue
import platform.UIKit.UIApplicationWillTerminateNotification
import platform.darwin.DISPATCH_TIME_NOW
import platform.darwin.dispatch_after
import platform.darwin.dispatch_async
import platform.darwin.dispatch_group_create
import platform.darwin.dispatch_group_enter
import platform.darwin.dispatch_group_leave
import platform.darwin.dispatch_group_wait
import platform.darwin.dispatch_queue_create
import platform.darwin.dispatch_semaphore_create
import platform.darwin.dispatch_semaphore_signal
import platform.darwin.dispatch_semaphore_t
import platform.darwin.dispatch_semaphore_wait
import platform.darwin.dispatch_time

internal actual fun defaultPlatform(): Platform = IosPlatform()

internal class IosPlatform : Platform {
    private val queue = dispatch_queue_create("sh-trail", null)

    // Every upload that has been asked for and not yet answered.
    private val uploads = dispatch_group_create()

    // Ephemeral: no cookies, no cache, nothing of the app's and nothing on disk.
    private val http = NSURLSession.sessionWithConfiguration(
        NSURLSessionConfiguration.ephemeralSessionConfiguration.apply {
            timeoutIntervalForRequest = TIMEOUT.inWholeSeconds.toDouble()
            timeoutIntervalForResource = TIMEOUT.inWholeSeconds.toDouble()
        },
    )

    override fun after(delay: Duration, block: () -> Unit) =
        dispatch_after(fromNow(delay), queue) { block() }

    override fun post(
        url: String,
        body: String,
        headers: () -> Map<String, String>,
        tls: Any?,
        done: (Boolean) -> Unit,
    ) {
        val answered = dispatch_semaphore_create(0)
        dispatch_group_enter(uploads)
        val finish = { delivered: Boolean ->
            done(delivered)
            dispatch_semaphore_signal(answered)
            dispatch_group_leave(uploads)
        }
        stayAwakeUntil(answered)
        dispatch_async(queue) {
            try {
                send(url, body, headers(), finish)
            } catch (_: Throwable) {
                finish(false)
            }
        }
    }

    private fun send(url: String, body: String, headers: Map<String, String>, finish: (Boolean) -> Unit) {
        val request = NSMutableURLRequest(uRL = checkNotNull(NSURL.URLWithString(url)))
        request.setHTTPMethod("POST")
        request.setHTTPBody(NSString.create(string = body).dataUsingEncoding(NSUTF8StringEncoding))
        for ((name, value) in headers) request.setValue(value, forHTTPHeaderField = name)
        http.dataTaskWithRequest(request) { _, response, _ ->
            // Same rule as everywhere: a 5xx is worth another go, a 4xx is not.
            val status = (response as? NSHTTPURLResponse)?.statusCode
            finish(status != null && status < 500)
        }.resume()
    }

    // iOS suspends an app moments after it leaves the screen, which is exactly
    // when the queue gets sent. This asks for the few seconds that takes. The
    // Foundation way of asking, since the UIKit one is off limits to extensions.
    private fun stayAwakeUntil(answered: dispatch_semaphore_t) {
        NSProcessInfo.processInfo.performExpiringActivityWithReason("sh-trail") { expired ->
            // The time is ours for as long as this block runs. Told that it is
            // up, let go of the block still waiting.
            if (expired) {
                dispatch_semaphore_signal(answered)
            } else {
                dispatch_semaphore_wait(answered, fromNow(TIMEOUT))
            }
        }
    }

    // Kotlin exceptions only. Swift errors and signals belong to a crash reporter.
    override fun onCrash(handler: (Failure) -> Unit) {
        var previous: ReportUnhandledExceptionHook? = null
        previous = setUnhandledExceptionHook { error ->
            try {
                handler(error.toFailure(fatal = true))
                drain()
            } catch (_: Throwable) {
            }
            // Returning would do for a crash on the main thread, but one in a
            // coroutine would then be survived, and only with this installed.
            previous?.invoke(error) ?: terminateWithUnhandledException(error)
        }
    }

    // Swiped away while on screen. Otherwise the app was in the background
    // first, and sent its queue then.
    override fun onExit(handler: () -> Unit) {
        NSNotificationCenter.defaultCenter.addObserverForName(
            name = UIApplicationWillTerminateNotification,
            `object` = null,
            queue = null,
        ) { _ ->
            handler()
            drain()
        }
    }

    // As on the JVM, the one place this waits.
    private fun drain() {
        dispatch_group_wait(uploads, fromNow(GRACE))
    }

    private fun fromNow(delay: Duration) = dispatch_time(DISPATCH_TIME_NOW, delay.inWholeNanoseconds)

    private companion object {
        val TIMEOUT = 10.seconds
        val GRACE = 1_500.milliseconds
    }
}
