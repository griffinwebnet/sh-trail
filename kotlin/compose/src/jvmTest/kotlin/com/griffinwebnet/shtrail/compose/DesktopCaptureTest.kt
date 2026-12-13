package com.griffinwebnet.shtrail.compose

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.BasicText
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.awt.ComposePanel
import androidx.compose.ui.awt.ComposeWindow
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.Popup
import com.griffinwebnet.shtrail.Trail
import com.sun.net.httpserver.HttpServer
import java.awt.Component
import java.awt.Container
import java.awt.GraphicsEnvironment
import java.awt.Window
import java.awt.event.InputEvent
import java.awt.event.KeyEvent
import java.awt.event.MouseEvent
import java.net.InetSocketAddress
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import javax.swing.JFrame
import javax.swing.SwingUtilities
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertEquals
import org.junit.Assume.assumeFalse

/**
 * Real windows and real AWT events, because the window is the part that differs
 * from Android. Needs a display; CI gives it a virtual one.
 */
class DesktopCaptureTest {
    private val batches = LinkedBlockingQueue<String>()
    private val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0).apply {
        createContext("/events") { exchange ->
            batches += exchange.requestBody.reader().readText()
            exchange.sendResponseHeaders(204, -1)
            exchange.close()
        }
        start()
    }
    private var window: Window? = null

    @BeforeTest
    fun setup() {
        assumeFalse("needs a display", GraphicsEnvironment.isHeadless())
        Trail.init {
            endpoint = "http://127.0.0.1:${server.address.port}/events"
            captureCrashes = false
        }
        sent()
    }

    @AfterTest
    fun stop() {
        SwingUtilities.invokeAndWait { window?.dispose() }
        server.stop(0)
    }

    /** Everything logged since the last call, as JSON. */
    private fun sent(): String {
        Trail.step("end")
        Trail.flush()
        val out = StringBuilder()
        while ("\"label\":\"end\"" !in out) out.append(checkNotNull(batches.poll(5, TimeUnit.SECONDS)) { "nothing arrived" })
        return out.toString()
    }

    private fun presses() = Regex("\"type\":\"ui.press\".*?\"label\":\"(.*?)\"").findAll(sent()).map { it.groupValues[1] }.toList()

    private fun show(content: @Composable () -> Unit) {
        SwingUtilities.invokeAndWait {
            window = ComposeWindow().apply {
                setSize(400, 400)
                setContent { TrailRoot { content() } }
                isVisible = true
            }
        }
        settle()
    }

    // Frames come off a timer, so there is nothing better to wait on.
    private fun settle() = Thread.sleep(400)

    private fun canvas(): Component {
        fun find(c: Component): Component? = when {
            c.mouseListeners.isNotEmpty() && c.javaClass.name.contains("skia", ignoreCase = true) -> c
            c is Container -> c.components.firstNotNullOfOrNull(::find)
            else -> null
        }
        return checkNotNull(find(window!!)) { "no canvas" }
    }

    private fun mouse(id: Int, x: Int, y: Int, button: Int) {
        val target = canvas()
        val mask = if (id == MouseEvent.MOUSE_RELEASED) 0 else InputEvent.getMaskForButton(button)
        SwingUtilities.invokeAndWait {
            target.dispatchEvent(MouseEvent(target, id, System.currentTimeMillis(), mask, x, y, 1, false, button))
        }
    }

    private fun click(x: Int, y: Int, toX: Int = x, button: Int = MouseEvent.BUTTON1) {
        mouse(MouseEvent.MOUSE_PRESSED, x, y, button)
        if (toX != x) mouse(MouseEvent.MOUSE_DRAGGED, toX, y, button)
        mouse(MouseEvent.MOUSE_RELEASED, toX, y, button)
        settle()
    }

    @Composable
    private fun Target(name: String, modifier: Modifier = Modifier, onClick: () -> Unit = {}) {
        Box(modifier.size(200.dp, 100.dp).clickable(onClick = onClick)) { BasicText(name) }
    }

    @Test
    fun aClickIsRecordedBeforeOnClickRuns() {
        var during = ""
        show { Target("Save", onClick = { during = Trail.currentTraceparent() }) }
        click(50, 50)
        assertContains(sent(), Regex("\"label\":\"Save\",\"outcome\":\"\",\"traceparent\":\"$during\""))
    }

    @Test
    fun aWobblyClickIsAClickAndLettingGoElsewhereIsNot() {
        var clicks = 0
        show { Column { Target("Save", onClick = { clicks++ }) } }
        click(20, 50, toX = 150)
        click(20, 50, toX = 350)
        assertEquals(1, clicks)
        assertEquals(listOf("Save"), presses())
    }

    @Test
    fun theOtherMouseButtonsDoNotPressThings() {
        show { Target("Save") }
        click(50, 50, button = MouseEvent.BUTTON3)
        assertEquals(emptyList(), presses())
    }

    @Test
    fun dialogsAndPopupsAreCapturedWhenAsked() {
        show {
            Target("Under")
            Dialog(onDismissRequest = {}) { Target("In dialog", Modifier.trailCapture().size(400.dp)) }
        }
        click(200, 200)
        assertEquals(listOf("In dialog"), presses())
        SwingUtilities.invokeAndWait { window?.dispose() }
        show {
            Target("Under")
            Popup { Target("In popup", Modifier.trailCapture()) }
        }
        click(50, 50)
        assertEquals(listOf("In popup"), presses())
    }

    @Test
    fun enterOnAFocusedControlIsAPress() {
        val focus = FocusRequester()
        var clicks = 0
        show { Target("OK", Modifier.focusRequester(focus), onClick = { clicks++ }) }
        SwingUtilities.invokeAndWait { focus.requestFocus() }
        settle()
        val target = canvas()
        for (id in listOf(KeyEvent.KEY_PRESSED, KeyEvent.KEY_RELEASED)) {
            SwingUtilities.invokeAndWait {
                target.dispatchEvent(KeyEvent(target, id, System.currentTimeMillis(), 0, KeyEvent.VK_ENTER, '\n'))
            }
        }
        settle()
        assertEquals(1, clicks)
        assertEquals(listOf("OK"), presses())
    }

    @Test
    fun composeInsideSwingWorks() {
        SwingUtilities.invokeAndWait {
            window = JFrame().apply {
                setSize(400, 400)
                contentPane.add(ComposePanel().apply { setContent { TrailRoot { Target("Embedded") } } })
                isVisible = true
            }
        }
        settle()
        click(50, 50)
        assertEquals(listOf("Embedded"), presses())
    }
}
