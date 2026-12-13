@file:Suppress("INVISIBLE_REFERENCE", "INVISIBLE_MEMBER")

package com.griffinwebnet.shtrail.compose

import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.requireOwner
import androidx.compose.ui.semantics.SemanticsOwner

// The same borrowed internal as on the web, for the same reason and with the
// same consequences, see Capture.web.kt.
internal actual fun CompositionLocalConsumerModifierNode.semanticsOwner(): SemanticsOwner? =
    requireOwner().semanticsOwner
