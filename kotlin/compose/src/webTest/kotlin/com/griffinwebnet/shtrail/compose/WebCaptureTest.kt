@file:OptIn(ExperimentalWasmJsInterop::class, ExperimentalComposeUiApi::class)

package com.griffinwebnet.shtrail.compose

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.ComposeViewport
import androidx.compose.ui.window.Popup
import com.griffinwebnet.shtrail.Trail
import kotlin.js.ExperimentalWasmJsInterop
import kotlin.js.js
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.TestResult
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext

/** A real viewport on a real page, pressed with real DOM events. */
class WebCaptureTest {
    private fun inPage(content: @Composable () -> Unit, test: suspend () -> Unit): TestResult = runTest {
        // Off the test clock: the browser draws when it feels like it.
        withContext(Dispatchers.Default) {
            catchUploads()
            Trail.init { endpoint = "/events" }
            Trail.flush()
            forgetUploads()
            ComposeViewport(viewportContainerId = addContainer()) { TrailRoot { content() } }
            var waited = 0
            while (!drawn()) {
                check(waited++ < 200) { "Compose never started" }
                delay(50)
            }
            delay(500)
            test()
        }
    }

    private suspend fun events(): String {
        Trail.flush()
        delay(50)
        return uploads()
    }

    private suspend fun presses() =
        Regex("\"type\":\"ui.press\".*?\"label\":\"(.*?)\"").findAll(events()).map { it.groupValues[1] }.toList()

    private suspend fun click(x: Int, y: Int, button: Int = 0) {
        pointer("pointerdown", x, y, button)
        pointer("pointerup", x, y, button)
        delay(200)
    }

    @Composable
    private fun Target(name: String, modifier: Modifier = Modifier, onClick: () -> Unit = {}) {
        Box(modifier.size(200.dp, 100.dp).clickable(onClick = onClick).semantics { contentDescription = name })
    }

    private var during = ""

    @Test
    fun aClickIsRecordedBeforeOnClickRuns() = inPage({
        Column {
            Target("Save", onClick = { during = Trail.currentTraceparent() })
            Target("Other")
        }
    }) {
        click(50, 50)
        val sent = events()
        assertTrue("\"label\":\"Save\",\"outcome\":\"\",\"traceparent\":\"$during\"" in sent, sent)
        click(50, 150)
        click(50, 150, button = 2)
        click(350, 350)
        assertEquals(listOf("Save", "Other"), presses())
    }

    @Test
    fun popupsAreCapturedWhenAsked() = inPage({
        Target("Under")
        Popup { Target("In popup", Modifier.trailCapture()) }
    }) {
        click(50, 50)
        assertEquals(listOf("In popup"), presses())
    }
}

private fun catchUploads() {
    js(
        """{
        globalThis.trailUploads = []
        globalThis.trailFetch = globalThis.trailFetch || globalThis.fetch
        globalThis.fetch = (url, options) => {
            if (url !== '/events') return globalThis.trailFetch(url, options)
            globalThis.trailUploads.push(options.body)
            return Promise.resolve({ status: 204 })
        }
        }""",
    )
}

// The canvas is in a shadow root, and is not there until Skiko has loaded.
private fun drawn(): Boolean = js(
    """{
    globalThis.trailCanvas = () => {
        const host = Array.from(document.querySelectorAll('.trail-test *')).find((e) => e.shadowRoot)
        return host ? host.shadowRoot.querySelector('canvas') : null
    }
    return globalThis.trailCanvas() !== null
    }""",
)

private fun forgetUploads() {
    js("globalThis.trailUploads = []")
}

private fun uploads(): String = js("globalThis.trailUploads.join()")

private fun addContainer(): String = js(
    """{
    document.querySelectorAll('.trail-test').forEach((old) => old.remove())
    const div = document.createElement('div')
    div.className = 'trail-test'
    div.id = 'trail-test-' + Math.random().toString(36).slice(2)
    div.style = 'position: fixed; left: 0; top: 0; width: 400px; height: 400px'
    document.body.appendChild(div)
    return div.id
    }""",
)

private fun pointer(type: String, x: Int, y: Int, button: Int) {
    js(
        """{
        globalThis.trailCanvas().dispatchEvent(new PointerEvent(type, {
            bubbles: true, composed: true, pointerId: 1, pointerType: 'mouse', isPrimary: true,
            clientX: x, clientY: y, button: button,
            buttons: type === 'pointerdown' ? (button === 2 ? 2 : 1) : 0
        }))
        }""",
    )
}
