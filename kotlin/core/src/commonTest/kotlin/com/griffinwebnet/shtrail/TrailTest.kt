package com.griffinwebnet.shtrail

import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotEquals
import kotlin.test.assertTrue
import kotlin.time.Duration
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.seconds
import kotlin.time.TestTimeSource

private const val ENDPOINT = "https://api.example.com/api/v1/events"

private class FakePlatform : Platform {
    val bodies = mutableListOf<String>()
    val headers = mutableListOf<Map<String, String>>()
    val timers = mutableListOf<() -> Unit>()
    var online = true
    var crash: ((Failure) -> Unit)? = null
    var exit: (() -> Unit)? = null

    override fun after(delay: Duration, block: () -> Unit) {
        timers += block
    }

    override fun post(
        url: String,
        body: String,
        headers: () -> Map<String, String>,
        tls: Any?,
        done: (Boolean) -> Unit,
    ) {
        if (online) {
            bodies += body
            this.headers += headers()
        }
        done(online)
    }

    override fun onCrash(handler: (Failure) -> Unit) {
        crash = handler
    }

    override fun onExit(handler: () -> Unit) {
        exit = handler
    }

    fun fireTimers() = timers.toList().also { timers.clear() }.forEach { it() }
}

class TrailTest {
    private val platform = FakePlatform()
    private val clock = TestTimeSource()

    @BeforeTest
    fun setup() {
        Trail.resetForTest(platform, clock)
        Trail.init {
            endpoint = ENDPOINT
            app = "test"
        }
        Trail.flush()
        platform.bodies.clear()
    }

    private fun sent(): String {
        Trail.flush()
        return platform.bodies.joinToString("\n")
    }

    private fun count(text: String, needle: String) = text.split(needle).size - 1

    @Test
    fun traceparentIsWhatTheServerAccepts() {
        assertTrue(Regex("00-[0-9a-f]{32}-[0-9a-f]{16}-01").matches(Trail.currentTraceparent()))
    }

    @Test
    fun requestsJoinThePressForFiveSecondsAndNoLonger() {
        val press = Trail.startInteraction()
        clock += 4_999.milliseconds
        assertEquals(press, Trail.currentTraceparent())
        clock += 1.milliseconds
        assertNotEquals(press, Trail.currentTraceparent())
    }

    @Test
    fun flushesAtTwentyEvents() {
        repeat(19) { Trail.step("s") }
        assertEquals(0, platform.bodies.size)
        Trail.step("s")
        assertEquals(1, platform.bodies.size)
    }

    @Test
    fun flushesOnTheTimer() {
        Trail.step("lonely")
        assertEquals(0, platform.bodies.size)
        platform.fireTimers()
        assertContains(platform.bodies.single(), "lonely")
    }

    @Test
    fun aFailedFlushIsRetriedInOrder() {
        platform.online = false
        Trail.step("first")
        Trail.flush()
        Trail.step("second")
        platform.online = true
        platform.fireTimers()
        val body = platform.bodies.single()
        assertTrue(body.indexOf("first") < body.indexOf("second"))
    }

    @Test
    fun overflowDropsOldestAndOwnsUpToIt() {
        platform.online = false
        repeat(510) { Trail.step("n$it") }
        platform.online = true
        val out = sent()
        assertFalse("\"n9\"" in out)
        assertTrue("\"n10\"" in out)
        assertTrue("\"n509\"" in out)
        assertEquals(1, count(out, "\"dropped\":10"), "the loss is reported exactly once")
    }

    // ingest.DefaultMaxEvents. Anything past it is discarded by the server.
    @Test
    fun aLongOfflineSpellGoesUpInBatchesTheServerWillTake() {
        platform.online = false
        repeat(450) { Trail.step("s") }
        platform.online = true
        Trail.flush()
        assertEquals(listOf(200, 200, 50), platform.bodies.map { count(it, "\"seq\":") })
    }

    @Test
    fun unknownTypesBecomeSteps() {
        Trail.log("made.up")
        assertContains(sent(), "\"type\":\"ui.step\"")
    }

    @Test
    fun navigationStampsLaterEvents() {
        Trail.navigated("home")
        Trail.navigated("user/{id}")
        Trail.navigated("user/{id}")
        Trail.step("after")
        val out = sent()
        assertEquals(2, count(out, "ui.nav"))
        assertContains(out, "\"fields\":{\"from\":\"home\"}")
        assertContains(out, "\"screen\":\"user/{id}\",\"target\":\"\",\"label\":\"after\"")
    }

    @Test
    fun hostileTextStaysInsideItsString() {
        Trail.step("a\"b\\c\nd\u0001", fields = mapOf("nan" to Double.NaN, "n" to 1, "x" to null))
        val out = sent()
        assertContains(out, """"label":"a\"b\\c\nd\u0001"""")
        assertContains(out, """"fields":{"nan":null,"n":1,"x":null}""")
    }

    @Test
    fun tokenIsSentAndAThrowingFieldIsSwallowed() {
        Trail.resetForTest(platform, clock)
        platform.headers.clear()
        Trail.init {
            endpoint = ENDPOINT
            token = { "abc" }
        }
        Trail.step("x", fields = mapOf("bad" to object {
            override fun toString(): String = error("no")
        }))
        Trail.flush()
        assertEquals("Bearer abc", platform.headers.single()["Authorization"])
    }

    @Test
    fun crashesAreRecordedAndFlushedAtOnce() {
        platform.crash!!(IllegalStateException("boom").toFailure(fatal = true))
        val body = platform.bodies.single()
        assertContains(body, "APP_CRASHED")
        assertContains(body, "IllegalStateException")
        assertContains(body, "boom")
    }

    @Test
    fun quittingSendsWhatIsQueued() {
        Trail.step("last")
        platform.exit!!()
        assertContains(platform.bodies.single(), "last")
    }

    @Test
    fun disabledRecordsNothing() {
        Trail.resetForTest(platform, clock)
        Trail.init {
            endpoint = ENDPOINT
            enabled = false
        }
        Trail.step("x")
        assertEquals("", sent())
        assertTrue(Trail.ignores("https://api.example.com/things"))
    }

    @Test
    fun ownEndpointAndConfiguredPathsAreIgnored() {
        Trail.init {
            endpoint = ENDPOINT
            ignorePaths = listOf("/health")
        }
        assertTrue(Trail.ignores(ENDPOINT))
        assertTrue(Trail.ignores("https://api.example.com/health/live?x=1"))
        assertFalse(Trail.ignores("https://api.example.com/things"))
    }

    @Test
    fun requestTargetsCarryNoQueryString() {
        Trail.request("GET", "https://api.example.com/things?token=secret", 200, 1.seconds, Trail.currentTraceparent())
        val out = sent()
        assertContains(out, "\"target\":\"/things\"")
        assertFalse("secret" in out)
    }
}
