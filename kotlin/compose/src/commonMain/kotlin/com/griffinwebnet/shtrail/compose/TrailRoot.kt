package com.griffinwebnet.shtrail.compose

import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Modifier
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.griffinwebnet.shtrail.EventType
import com.griffinwebnet.shtrail.Trail

/**
 * Put this around the whole app, once. On desktop that is once per window.
 *
 * ```
 * setContent { TrailRoot { App() } }
 * ```
 *
 * Records every press inside it, including on controls added later by somebody
 * who has never heard of this, and sends what is queued when the app goes to
 * the background.
 *
 * Dialogs, sheets and menus are windows of their own and are not inside it.
 * Give those [trailCapture].
 */
@Composable
public fun TrailRoot(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    val owner = LocalLifecycleOwner.current
    DisposableEffect(owner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_STOP) {
                Trail.log(EventType.LIFECYCLE, target = "background")
                // Now, not on the timer: a backgrounded app can be killed
                // without being told, and the queue would go with it.
                Trail.flush()
            }
        }
        owner.lifecycle.addObserver(observer)
        onDispose { owner.lifecycle.removeObserver(observer) }
    }
    Box(modifier.trailCapture(), propagateMinConstraints = true) { content() }
}

/**
 * Records navigation. Works with whichever router you use:
 *
 * ```
 * val entry by navController.currentBackStackEntryAsState()
 * TrailScreen(entry?.destination?.route)
 * ```
 *
 * Pass the route pattern rather than the filled-in route, or the arguments end
 * up in the log. Null, before there is a destination, is ignored.
 */
@Composable
public fun TrailScreen(route: String?) {
    LaunchedEffect(route) {
        if (route != null) Trail.navigated(route)
    }
}
