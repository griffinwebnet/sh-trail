package com.griffinwebnet.shtrail

import kotlin.concurrent.Volatile
import kotlin.concurrent.atomics.AtomicBoolean
import kotlin.concurrent.atomics.AtomicReference
import kotlin.concurrent.atomics.ExperimentalAtomicApi
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlin.time.TimeMark
import kotlin.time.TimeSource

// sh-trail, the Kotlin half. Same job as js/index.js and the same wire format,
// so the Go side cannot tell which one it is talking to.
//
// Same rules too, in the same order:
//   1. Never break the app. Swallow everything.
//   2. Never block.
//   3. Never grow forever, and say so when something was thrown away.

/** Event types the server accepts. Anything else is recorded as [STEP]. */
public object EventType {
    public const val PRESS: String = "ui.press"
    public const val NAV: String = "ui.nav"
    public const val SUBMIT: String = "ui.submit"
    public const val ERROR: String = "ui.error"
    public const val PERMISSION: String = "ui.permission"
    public const val STEP: String = "ui.step"
    public const val API_CALL: String = "api.call"
    public const val LIFECYCLE: String = "app.lifecycle"

    internal val known = setOf(PRESS, NAV, SUBMIT, ERROR, PERMISSION, STEP, API_CALL, LIFECYCLE)
}

public class TrailOptions {
    /** Where batches are POSTed. Absolute, except on the web: an app has no origin to be relative to. */
    public var endpoint: String = ""

    /** Names the emitting app when several report to one trail. */
    public var app: String = ""

    /** Set false to disable capture entirely. */
    public var enabled: Boolean = true

    /** Optional bearer token for the batch request. Called off the main thread. */
    public var token: (() -> String?)? = null

    /** Path prefixes whose requests are not logged. The endpoint is always excluded. */
    public var ignorePaths: List<String> = emptyList()

    /** Record uncaught exceptions as `ui.error`, before the app goes down if it is going to. */
    public var captureCrashes: Boolean = true

    // Set through sslContext on the JVM. The type does not exist elsewhere.
    internal var tls: Any? = null
}

@OptIn(ExperimentalAtomicApi::class)
public object Trail {
    private const val MAX_BUFFER = 500
    private const val FLUSH_AT = 20

    // The server truncates a batch past 200 events, so a long offline spell has
    // to go up in pieces or most of it is thrown away on arrival.
    private const val MAX_BATCH = 200
    private val FLUSH_AFTER = 10.seconds

    // How long a press keeps claiming the requests that follow it. Matches the
    // browser half; see INTERACTION_MS in js/index.js for how scientific it is.
    private val INTERACTION = 5.seconds

    private class Interaction(val traceparent: String, val at: TimeMark)

    private class Event(val json: String)

    // Replaced whole, never mutated. Presses arrive on the main thread and
    // requests finish wherever they like, and this is the cheapest way to not
    // have a lock in a logger.
    private data class State(
        val buffer: List<Event> = emptyList(),
        val dropped: Int = 0,
        val seq: Int = 0,
        val scheduled: Boolean = false,
    )

    private val state = AtomicReference(State())
    private val interaction = AtomicReference<Interaction?>(null)
    private val installed = AtomicBoolean(false)

    @Volatile private var options = TrailOptions()
    @Volatile private var screen = ""
    @Volatile private var debugOn = false

    // Swapped by tests.
    @Volatile internal var platform: Platform = defaultPlatform()
    @Volatile internal var clock: TimeSource = TimeSource.Monotonic

    /** One id per app launch, tying together events from before anyone signed in. */
    public val session: String = randomHex(6)

    /** Start recording. Call once, as early as possible. */
    public fun init(configure: TrailOptions.() -> Unit) {
        quietly {
            options = TrailOptions().apply(configure)
            if (!options.enabled || !installed.compareAndSet(false, true)) return
            if (options.captureCrashes) {
                platform.onCrash { failure ->
                    logError(failure, target = "uncaught", outcome = if (failure.fatal) "APP_CRASHED" else "UNCAUGHT")
                    flush()
                }
            }
            // Closing a desktop window ends the process, timer and all.
            platform.onExit(::flush)
            log(EventType.LIFECYCLE, target = "start", fields = mapOf("app" to options.app))
        }
    }

    /**
     * Record something that happened.
     *
     * @param target id of the control or thing involved
     * @param label human-readable name, worth far more in a trail than an id
     * @param outcome stable code, e.g. `PERMISSION_DENIED_CAMERA`
     * @param traceparent overrides the correlating trace; normally inferred
     */
    public fun log(
        type: String,
        target: String = "",
        label: String = "",
        outcome: String = "",
        fields: Map<String, Any?> = emptyMap(),
        traceparent: String? = null,
        screen: String? = null,
    ) {
        if (!options.enabled) return
        quietly {
            val known = if (type in EventType.known) type else EventType.STEP
            val trace = traceparent ?: currentTraceparent()
            if (debugOn) mirror(known, trace, target, label, outcome, fields)

            val next = update { s ->
                val event = Event(
                    json {
                        field("seq", s.seq + 1)
                        field("type", known)
                        field("screen", screen ?: this@Trail.screen)
                        field("target", target)
                        field("label", label)
                        field("outcome", outcome)
                        field("traceparent", trace)
                        field("fields", fields)
                    },
                )
                // Drop oldest: the recent past explains the present.
                val full = s.buffer.size >= MAX_BUFFER
                s.copy(
                    buffer = (if (full) s.buffer.drop(1) else s.buffer) + event,
                    dropped = if (full) s.dropped + 1 else s.dropped,
                    seq = s.seq + 1,
                )
            }
            if (next.buffer.size == FLUSH_AT) flush() else schedule()
        }
    }

    /** Record a named sub-step, for flows where "a press happened" is not enough. */
    public fun step(name: String, outcome: String = "", fields: Map<String, Any?> = emptyMap()) {
        log(EventType.STEP, label = name, outcome = outcome, fields = fields)
    }

    /** Record a caught error. */
    public fun error(error: Throwable, target: String = "", outcome: String = "") {
        quietly { logError(error.toFailure(), target, outcome) }
    }

    /**
     * Record a move to another screen. Everything logged afterwards carries it.
     *
     * Pass the route pattern (`user/{id}`), not the filled-in route, unless you
     * are happy for the arguments to be in the log.
     */
    public fun navigated(to: String) {
        val from = screen
        if (to == from) return
        screen = to
        log(EventType.NAV, target = to, fields = mapOf("from" to from), screen = to)
    }

    /** The `traceparent` a request should carry, starting a trace if none is live. */
    public fun currentTraceparent(): String {
        val live = interaction.load()
        if (live != null && live.at.elapsedNow() < INTERACTION) return live.traceparent
        return startInteraction()
    }

    /**
     * Start a new trace for a user action. Requests made in the next few seconds
     * join it. The Compose adapter calls this; you only need it for input that
     * is not a press, a hardware scanner or a voice command.
     */
    public fun startInteraction(): String {
        val traceparent = "00-${randomHex(16)}-${randomHex(8)}-01"
        interaction.store(Interaction(traceparent, clock.markNow()))
        return traceparent
    }

    /** Whether requests to [url] should be left alone. For HTTP adapters. */
    public fun ignores(url: String): Boolean {
        val o = options
        if (!o.enabled) return true
        if (o.endpoint.isNotEmpty() && url.substringBefore('?') == o.endpoint.substringBefore('?')) return true
        val path = pathOf(url)
        return o.ignorePaths.any { path.startsWith(it) }
    }

    /** Record a finished request. For HTTP adapters; [status] 0 means no response arrived. */
    public fun request(
        method: String,
        url: String,
        status: Int,
        took: Duration,
        traceparent: String,
        error: Throwable? = null,
    ) {
        val fields = buildMap<String, Any?> {
            put("method", method)
            put("status", status)
            put("ms", took.inWholeMilliseconds)
            if (error != null) put("error", error.message ?: error::class.simpleName)
        }
        log(
            EventType.API_CALL,
            target = pathOf(url),
            outcome = if (error != null) "NETWORK_UNREACHABLE" else "",
            fields = fields,
            traceparent = traceparent,
        )
    }

    /** Mirror every event to stdout (Logcat on Android, the console on the web) as it happens. */
    public fun debug(on: Boolean = true) {
        debugOn = on
    }

    /** Send whatever has queued. Returns immediately and never throws. */
    public fun flush() {
        quietly {
            val o = options
            if (o.endpoint.isEmpty()) return

            var taken = State()
            update { s ->
                taken = s
                s.copy(buffer = emptyList(), dropped = 0)
            }
            if (taken.buffer.isEmpty()) return

            taken.buffer.chunked(MAX_BATCH).forEachIndexed { i, events ->
                // Report the loss once, not once per chunk.
                val dropped = if (i == 0) taken.dropped else 0
                send(o, events, dropped)
            }
        }
    }

    private fun send(o: TrailOptions, events: List<Event>, dropped: Int) {
        val body = json {
            field("session", session)
            field("app", o.app)
            field("dropped", dropped)
            raw("events", events.joinToString(",", "[", "]") { it.json })
        }
        platform.post(
            url = o.endpoint,
            body = body,
            headers = {
                buildMap {
                    put("Content-Type", "application/json")
                    put("X-Trail-Session", session)
                    o.token?.invoke()?.let { put("Authorization", "Bearer $it") }
                }
            },
            tls = o.tls,
            done = { delivered -> if (!delivered) quietly { requeue(events, dropped) } },
        )
    }

    private fun requeue(events: List<Event>, alreadyDropped: Int) {
        update { s ->
            val keep = events.takeLast((MAX_BUFFER - s.buffer.size).coerceAtLeast(0))
            s.copy(
                buffer = keep + s.buffer,
                dropped = s.dropped + alreadyDropped + (events.size - keep.size),
            )
        }
        schedule()
    }

    private fun schedule() {
        var mine = false
        update { s ->
            mine = !s.scheduled
            s.copy(scheduled = true)
        }
        if (!mine) return
        platform.after(FLUSH_AFTER) {
            update { it.copy(scheduled = false) }
            flush()
        }
    }

    private fun logError(failure: Failure, target: String, outcome: String) {
        log(
            EventType.ERROR,
            target = target,
            label = failure.name,
            outcome = outcome,
            fields = mapOf(
                "message" to failure.message,
                // The top few frames identify the failure; the rest is bulk.
                "stack" to failure.stack.take(5).joinToString(" | ") { it.trim().replace(Regex("\\s+"), " ") },
            ),
        )
    }

    private fun mirror(
        type: String,
        traceparent: String,
        target: String,
        label: String,
        outcome: String,
        fields: Map<String, Any?>,
    ) {
        println(
            buildString {
                append("sh-trail ").append(type).append(" trace=").append(traceparent.drop(3).take(8))
                if (target.isNotEmpty()) append(" id=").append(target)
                if (label.isNotEmpty()) append(" \"").append(label).append('"')
                if (outcome.isNotEmpty()) append(' ').append(outcome)
                if (fields.isNotEmpty()) append(' ').append(fields)
            },
        )
    }

    private inline fun update(change: (State) -> State): State {
        while (true) {
            val before = state.load()
            val after = change(before)
            if (state.compareAndSet(before, after)) return after
        }
    }

    // Telemetry must never surface an error to the app.
    private inline fun quietly(block: () -> Unit) {
        try {
            block()
        } catch (_: Throwable) {
        }
    }

    internal fun resetForTest(platform: Platform, clock: TimeSource) {
        this.platform = platform
        this.clock = clock
        options = TrailOptions()
        screen = ""
        debugOn = false
        state.store(State())
        interaction.store(null)
        installed.store(false)
    }
}

internal fun pathOf(url: String): String {
    val afterScheme = url.substringAfter("://", missingDelimiterValue = "")
    val path = if (afterScheme.isEmpty()) url else "/" + afterScheme.substringAfter('/', "")
    return path.substringBefore('?').substringBefore('#')
}
