package com.griffinwebnet.shtrail.compose

import androidx.compose.runtime.tooling.ComposeToolingApi
import androidx.compose.ui.ComposeDesktopEntryPoint
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.awt.LocalAwtWindow
import androidx.compose.ui.layout.findRootCoordinates
import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.currentValueOf
import androidx.compose.ui.node.requireLayoutCoordinates
import androidx.compose.ui.semantics.SemanticsOwner
import java.awt.Component
import java.awt.Container

// A desktop window has several owners: its content, one per dialog or popup
// open in it, and more if Compose is embedded in Swing. The right one is the
// one whose layout this node is part of.
@OptIn(ComposeToolingApi::class, ExperimentalComposeUiApi::class)
internal actual fun CompositionLocalConsumerModifierNode.semanticsOwner(): SemanticsOwner? {
    val window = currentValueOf(LocalAwtWindow) ?: return null
    val root = requireLayoutCoordinates().findRootCoordinates()
    return window.tree()
        .filterIsInstance<ComposeDesktopEntryPoint>()
        .flatMap { it.semanticsOwners }
        .firstOrNull { it.rootSemanticsNode.layoutInfo.coordinates.findRootCoordinates() == root }
}

private fun Component.tree(): Sequence<Component> = sequence {
    yield(this@tree)
    if (this@tree is Container) components.forEach { yieldAll(it.tree()) }
}
