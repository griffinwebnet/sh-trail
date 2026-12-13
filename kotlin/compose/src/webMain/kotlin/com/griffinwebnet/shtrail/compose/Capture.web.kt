@file:Suppress("INVISIBLE_REFERENCE", "INVISIBLE_MEMBER")

package com.griffinwebnet.shtrail.compose

import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.requireOwner
import androidx.compose.ui.semantics.SemanticsOwner

// Compose for the web has no public way to ask what is on the screen, so this
// borrows the one it uses itself. Kotlin warns about it, reasonably. If a later
// Compose moves it, the build breaks here, which is the good outcome. The other
// one is an app bringing such a Compose along, where this should throw and leave
// CAPTURE_UNAVAILABLE in the trail.
internal actual fun CompositionLocalConsumerModifierNode.semanticsOwner(): SemanticsOwner? =
    requireOwner().semanticsOwner
