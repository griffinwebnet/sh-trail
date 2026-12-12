package com.griffinwebnet.shtrail.compose

import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.RootForTest
import androidx.compose.ui.node.currentValueOf
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.SemanticsOwner

// RootForTest is named for its main customer, but it is public API and the view
// hosting a composition always implements it. A dialog has its own view, and
// LocalView is already the right one there.
internal actual fun CompositionLocalConsumerModifierNode.semanticsOwner(): SemanticsOwner? =
    (currentValueOf(LocalView) as? RootForTest)?.semanticsOwner
