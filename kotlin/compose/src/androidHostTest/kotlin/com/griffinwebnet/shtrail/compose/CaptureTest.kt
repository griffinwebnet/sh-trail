package com.griffinwebnet.shtrail.compose

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.InputModeManager
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.test.swipeUp
import androidx.compose.ui.unit.dp
import com.griffinwebnet.shtrail.Trail
import com.sun.net.httpserver.HttpServer
import java.net.InetSocketAddress
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import org.json.JSONObject
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36])
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class CaptureTest {
    @get:Rule
    val compose = createComposeRule()

    // A real server, so this covers the client on Android as well.
    private val batches = LinkedBlockingQueue<JSONObject>()
    private val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0).apply {
        createContext("/events") { exchange ->
            batches += JSONObject(exchange.requestBody.reader().readText())
            exchange.sendResponseHeaders(204, -1)
            exchange.close()
        }
        start()
    }

    @BeforeTest
    fun setup() {
        Trail.init {
            endpoint = "http://127.0.0.1:${server.address.port}/events"
            captureCrashes = false
        }
        events()
    }

    @AfterTest
    fun stop() = server.stop(0)

    /** Everything logged since the last call. */
    private fun events(): List<JSONObject> {
        Trail.step("end")
        Trail.flush()
        val out = mutableListOf<JSONObject>()
        while (out.lastOrNull()?.getString("label") != "end") {
            val batch = checkNotNull(batches.poll(5, TimeUnit.SECONDS)) { "nothing arrived" }.getJSONArray("events")
            repeat(batch.length()) { out += batch.getJSONObject(it) }
        }
        return out.dropLast(1)
    }

    private fun presses() = events().filter { it.getString("type") == "ui.press" }

    private fun content(body: @Composable () -> Unit) = compose.setContent { TrailRoot { body() } }

    @Test
    fun aButtonIsNamedByItsText() {
        content { Button(onClick = {}) { Text("Sign in") } }
        compose.onNodeWithText("Sign in").performClick()
        val press = presses().single()
        assertEquals("Sign in", press.getString("label"))
        assertEquals("Button", press.getJSONObject("fields").getString("role"))
    }

    @Test
    fun explicitNameThenDescriptionThenTag() {
        content {
            Column {
                IconButton(onClick = {}, modifier = Modifier.trail("refresh").testTag("a")) { Box(Modifier.size(8.dp)) }
                IconButton(onClick = {}, modifier = Modifier.testTag("b")) {
                    Box(Modifier.size(8.dp).semantics { contentDescription = "Close" })
                }
            }
        }
        compose.onNodeWithTag("a").performClick()
        compose.onNodeWithTag("b").performClick()
        assertEquals(
            listOf("refresh" to "refresh", "b" to "Close"),
            presses().map { it.getString("target") to it.getString("label") },
        )
    }

    @Test
    fun theTraceExistsBeforeOnClickRuns() {
        var during = ""
        content { Button(onClick = { during = Trail.currentTraceparent() }) { Text("Go") } }
        compose.onNodeWithText("Go").performClick()
        assertEquals(during, presses().single().getString("traceparent"))
    }

    @Test
    fun theInnermostControlWins() {
        content {
            Box(Modifier.fillMaxSize().clickable {}) {
                Text("Card")
                Button(onClick = {}) { Text("Delete") }
            }
        }
        compose.onNodeWithText("Delete").performClick()
        assertEquals("Delete", presses().single().getString("label"))
    }

    @Test
    fun scrollsAndEmptySpaceAreNotPresses() {
        content {
            LazyColumn(Modifier.fillMaxSize().testTag("list")) {
                items(100) { Text("Row $it", Modifier.clickable {}) }
            }
        }
        compose.onNodeWithTag("list").performTouchInput { swipeUp() }
        assertEquals(0, presses().size)
    }

    @Test
    fun disabledControlsAreRecordedAsSuch() {
        content { Button(onClick = {}, enabled = false) { Text("Save") } }
        compose.onNodeWithText("Save").performTouchInput { down(center); up() }
        assertEquals(true, presses().single().getJSONObject("fields").getBoolean("disabled"))
    }

    @Test
    fun typedTextIsNeverLogged() {
        content { TextField("hunter2", {}, label = { Text("Password") }, modifier = Modifier.testTag("pw")) }
        compose.onNodeWithTag("pw").performClick()
        val press = presses().single()
        assertEquals("Password", press.getString("label"))
        assertFalse("hunter2" in press.toString())
    }

    @OptIn(ExperimentalTestApi::class)
    @Test
    fun keyboardActivationIsAPress() {
        val focus = FocusRequester()
        var clicks = 0
        lateinit var input: InputModeManager
        content {
            input = LocalInputModeManager.current
            Button(onClick = { clicks++ }, modifier = Modifier.focusRequester(focus).testTag("ok")) { Text("OK") }
        }
        // Buttons do not take focus in touch mode.
        compose.runOnIdle {
            input.requestInputMode(InputMode.Keyboard)
            focus.requestFocus()
        }
        compose.onNodeWithTag("ok").performKeyInput { pressKey(Key.Enter) }
        assertEquals(1, clicks)
        assertEquals("OK", presses().single().getString("label"))
    }

    @Test
    fun dialogsAreCapturedWhenAsked() {
        content {
            AlertDialog(
                onDismissRequest = {},
                confirmButton = { TextButton(onClick = {}) { Text("Delete it") } },
                modifier = Modifier.trailCapture(),
            )
        }
        compose.onNodeWithText("Delete it").performClick()
        assertEquals("Delete it", presses().single().getString("label"))
    }

    @Test
    fun nestedCapturesRecordOnce() {
        content { Box(Modifier.trailCapture()) { Button(onClick = {}) { Text("Once") } } }
        compose.onNodeWithText("Once").performClick()
        assertEquals(1, presses().size)
    }

    @Test
    fun screensAreRecorded() {
        content { TrailScreen("user/{id}") }
        compose.onRoot()
        compose.waitForIdle()
        assertEquals("user/{id}", events().single { it.getString("type") == "ui.nav" }.getString("target"))
    }
}
