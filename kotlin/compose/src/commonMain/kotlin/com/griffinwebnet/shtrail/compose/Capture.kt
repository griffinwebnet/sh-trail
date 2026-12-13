package com.griffinwebnet.shtrail.compose

import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEvent
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.KeyInputModifierNode
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.pointer.PointerEvent
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerId
import androidx.compose.ui.input.pointer.PointerType
import androidx.compose.ui.input.pointer.changedToDownIgnoreConsumed
import androidx.compose.ui.input.pointer.changedToUpIgnoreConsumed
import androidx.compose.ui.input.pointer.isPrimaryPressed
import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.ModifierNodeElement
import androidx.compose.ui.node.PointerInputModifierNode
import androidx.compose.ui.node.TraversableNode
import androidx.compose.ui.node.currentValueOf
import androidx.compose.ui.node.findNearestAncestor
import androidx.compose.ui.node.requireLayoutCoordinates
import androidx.compose.ui.platform.InspectorInfo
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsConfiguration
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsOwner
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.SemanticsPropertyKey
import androidx.compose.ui.semantics.getAllSemanticsNodes
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntSize
import com.griffinwebnet.shtrail.EventType
import com.griffinwebnet.shtrail.Trail

/**
 * Records presses inside this element. [TrailRoot] applies it to the app; apply
 * it yourself to anything that opens its own window:
 *
 * ```
 * AlertDialog(modifier = Modifier.trailCapture(), ...)
 * ```
 *
 * Nesting it is harmless, a press is recorded once.
 */
public fun Modifier.trailCapture(): Modifier = this then CaptureElement

/**
 * Names a control in the trail. Wins over its description and text, and is the
 * way to name an icon that has neither.
 */
public fun Modifier.trail(name: String): Modifier = semantics { this[TrailName] = name }

internal val TrailName = SemanticsPropertyKey<String>("TrailName", mergePolicy = { own, child -> own ?: child })

/** The semantics of the window this node is in, or null where it cannot be had. */
internal expect fun CompositionLocalConsumerModifierNode.semanticsOwner(): SemanticsOwner?

private object CaptureElement : ModifierNodeElement<CaptureNode>() {
    override fun create() = CaptureNode()
    override fun update(node: CaptureNode) = Unit
    override fun hashCode() = "trailCapture".hashCode()
    override fun equals(other: Any?) = other === this
    override fun InspectorInfo.inspectableProperties() {
        name = "trailCapture"
    }
}

/**
 * The delegated listener, Compose edition. It watches input on its way down to
 * the controls, never consumes any, and asks the semantics tree, the thing
 * screen readers use, what was under the finger.
 */
private class CaptureNode :
    Modifier.Node(),
    PointerInputModifierNode,
    KeyInputModifierNode,
    CompositionLocalConsumerModifierNode,
    TraversableNode {

    override val traverseKey: Any get() = CaptureElement

    private var pressed: PointerId? = null
    private var downAt = Offset.Zero
    private var downOn: Int? = null
    private var complained = false

    override fun onPointerEvent(pointerEvent: PointerEvent, pass: PointerEventPass, bounds: IntSize) = quietly {
        when (pass) {
            // Runs before any control sees the event, so the trace exists by
            // the time onClick makes its request.
            PointerEventPass.Initial -> watch(pointerEvent)
            // Runs after they have all had it, so this knows who took it.
            PointerEventPass.Final -> letGoOfDrags(pointerEvent)
            else -> Unit
        }
    }

    private fun watch(event: PointerEvent) {
        for (change in event.changes) {
            if (change.changedToDownIgnoreConsumed()) {
                // The other mouse buttons do not press things.
                val secondary = change.type == PointerType.Mouse && !event.buttons.isPrimaryPressed
                if (pressed == null && !secondary) {
                    pressed = change.id
                    downAt = change.position
                    downOn = controlAt(change.position)?.id
                }
            } else if (change.id == pressed && change.changedToUpIgnoreConsumed()) {
                pressed = null
                // Same rule the controls use: it counts if you let go of what
                // you pressed, however much the hand wobbled in between.
                controlAt(change.position)?.takeIf { it.id == downOn }?.let(::record)
            }
        }
        if (event.changes.none { it.pressed }) pressed = null
    }

    // Movement somebody else claimed is a scroll or a drag.
    private fun letGoOfDrags(event: PointerEvent) {
        val change = event.changes.firstOrNull { it.id == pressed } ?: return
        val slop = currentValueOf(LocalViewConfiguration).touchSlop
        if (change.isConsumed && (change.position - downAt).getDistance() > slop) pressed = null
    }

    override fun onCancelPointerInput() {
        pressed = null
    }

    // Keyboards, D-pads and TV remotes press things too.
    override fun onPreKeyEvent(event: KeyEvent): Boolean {
        quietly {
            if (event.type == KeyEventType.KeyUp && event.key in ACTIVATION_KEYS) {
                controls()
                    .lastOrNull { it.config.getOrNull(SemanticsProperties.Focused) == true }
                    // Space in a text field is a space.
                    ?.takeIf { SemanticsActions.SetText !in it.config }
                    ?.let(::record)
            }
        }
        return false
    }

    override fun onKeyEvent(event: KeyEvent): Boolean = false

    private fun controlAt(position: Offset): SemanticsNode? {
        val point = requireLayoutCoordinates().localToRoot(position)
        val controls = controls()
        // Later is nearer the user: children follow parents, and what is drawn
        // on top follows what is under it. Small controls accept touches a
        // little outside themselves, but only if nothing is really there.
        return controls.lastOrNull { point in it.boundsInRoot }
            ?: controls.lastOrNull { point in it.touchBoundsInRoot }
    }

    private fun controls(): List<SemanticsNode> {
        if (findNearestAncestor(CaptureElement) != null) return emptyList() // it has this covered
        val owner = try {
            semanticsOwner()
        } catch (_: Throwable) {
            null
        }
        if (owner == null && !complained) {
            // A trail with no presses in it looks exactly like a user who
            // pressed nothing, so say which one this is.
            complained = true
            Trail.step("compose.capture", outcome = "CAPTURE_UNAVAILABLE")
        }
        return owner
            ?.getAllSemanticsNodes(mergingEnabled = true)
            ?.filter { SemanticsActions.OnClick in it.config }
            .orEmpty()
    }

    private fun record(control: SemanticsNode) {
        val config = control.config
        Trail.startInteraction()
        Trail.log(
            EventType.PRESS,
            target = config.getOrNull(TrailName) ?: config.getOrNull(SemanticsProperties.TestTag) ?: "",
            label = labelOf(config),
            fields = buildMap {
                config.getOrNull(SemanticsProperties.Role)?.let { put("role", it.toString()) }
                if (SemanticsProperties.Disabled in config) put("disabled", true)
            },
        )
    }

    private companion object {
        val ACTIVATION_KEYS = setOf(Key.Enter, Key.NumPadEnter, Key.Spacebar, Key.DirectionCenter)
    }
}

// Text is what is written on the control. What somebody typed into it is
// EditableText, which is deliberately not read here: that is how a password
// ends up in a log.
private fun labelOf(config: SemanticsConfiguration): String {
    val label = config.getOrNull(TrailName)
        ?: config.getOrNull(SemanticsProperties.ContentDescription)?.joinToString(" ")?.ifBlank { null }
        ?: config.getOrNull(SemanticsProperties.Text)?.joinToString(" ") { it.text }?.ifBlank { null }
        ?: config.getOrNull(SemanticsActions.OnClick)?.label
        ?: ""
    val line = label.replace(Regex("\\s+"), " ").trim()
    return if (line.length > 80) line.take(80) + "…" else line
}

// Never interfere with the interaction itself.
private inline fun quietly(block: () -> Unit) {
    try {
        block()
    } catch (_: Throwable) {
    }
}
