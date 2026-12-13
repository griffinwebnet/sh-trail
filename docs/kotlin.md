# Kotlin integration

| Module | For | Since |
| --- | --- | --- |
| `sh-trail-core` | the client, standard library only | 0.2.0 |
| `sh-trail-ktor` | correlating Ktor requests | 0.2.0 |
| `sh-trail-compose` | capturing presses and navigation, Android | 0.2.1 |
| | the same on desktop | 0.2.2 |
| all three | the web, `wasmJs` and `js` | 0.2.3 |
| all three | iOS, `iosArm64` and `iosSimulatorArm64` | 0.2.4 |

Android, iOS, the desktop JVM and the browser, from `commonMain` if you like.
The iOS part is new and has been compiled but not yet run on a device or
simulator.

## Install

Not on Maven Central, for the same reason the browser half is not on npm: one
less account to own. Check the repo out at a tag, a submodule is the easy way,
and let Gradle build it:

```sh
git submodule add https://github.com/griffinwebnet/sh-trail third_party/sh-trail
git -C third_party/sh-trail checkout v0.2.4
```

```kotlin
// settings.gradle.kts
includeBuild("third_party/sh-trail/kotlin")

// build.gradle.kts
implementation("com.github.griffinwebnet.sh-trail:sh-trail-core")
implementation("com.github.griffinwebnet.sh-trail:sh-trail-ktor")
implementation("com.github.griffinwebnet.sh-trail:sh-trail-compose")
```

Built with Kotlin 2.5, Ktor 3.6 and Compose 1.12. Android needs `minSdk` 24 or
later and the `INTERNET` permission.

## Startup

Once, as early as possible. On Android that is `Application.onCreate`:

```kotlin
Trail.init {
    endpoint = "https://api.example.com/api/v1/events"
    app = "my-app"
    token = { tokens.current() }     // optional, called off the main thread
}
```

On iOS, next to the view controller, which is also where the capture goes:

```kotlin
fun MainViewController(): UIViewController {
    Trail.init { endpoint = "https://api.example.com/api/v1/events" }
    return ComposeUIViewController { TrailRoot { App() } }
}
```

iOS blocks plain `http://` unless `Info.plist` allows it, and blocked batches
look like being offline. For a server on your own network while developing, set
`NSAllowsLocalNetworking` under `NSAppTransportSecurity`.

On the server it is the same `ingest.Handler` the browser uses.

## Compose

```kotlin
setContent { TrailRoot { App() } }
```

On desktop, once per window:

```kotlin
application {
    Window(onCloseRequest = ::exitApplication) { TrailRoot { App() } }
}
```

On the web:

```kotlin
ComposeViewport { TrailRoot { App() } }
```

Every press inside it is recorded, with no change to any component, including
presses from a keyboard, D-pad or TV remote. It reads the semantics tree, the
same one screen readers use. The queue is also sent when the app goes to the
background or is closed.

Controls are named by `Modifier.trail` → `contentDescription` → visible text →
click label. Give icon-only controls one of those:

```kotlin
IconButton(onClick = reload, modifier = Modifier.trail("refresh")) { ... }
```

What somebody typed into a field is never read.

**Dialogs, sheets, popups and menus are separate windows** and need the capture
themselves:

```kotlin
AlertDialog(modifier = Modifier.trailCapture(), ...)
```

A desktop `DialogWindow` has no modifier; put `TrailRoot` around its content.

Navigation, with whichever router you use:

```kotlin
val entry by navController.currentBackStackEntryAsState()
TrailScreen(entry?.destination?.route)
```

`shtrail-check --kotlin` reports a missing root, a dialog without the capture
and an icon nobody named, see [checker.md](checker.md).

Not captured: controls activated through TalkBack or VoiceOver, which call them
directly without a touch, and anything that is not Compose: classic Views, UIKit
and SwiftUI, Swing components, the desktop menu bar and tray, HTML around the
viewport. If the capture cannot read a window at all it says so once, with
`CAPTURE_UNAVAILABLE`. On desktop that means `compose.layers.type` has been set
to `WINDOW`, and only affects dialogs and popups.

### Compose versions on the web and iOS

Compose has no public way to ask what was pressed on these two, so this uses an
internal one, built against Compose 1.12. Keep to that version there.
Android and desktop use public API and are not so particular.

## Requests

```kotlin
val client = HttpClient { install(TrailHttp) }
```

Every request gets `traceparent`, joins the interaction that caused it, and is
recorded with its status and duration. A cancelled request is not recorded as a
failure, leaving a screen is not an outage. One that ran into `HttpTimeout` is.

On the web, an API on another origin has to allow the `traceparent` and
`X-Trail-Session` headers (`Access-Control-Allow-Headers`), or the browser blocks
the request. Put it in `ignorePaths` if you cannot change it.

There is no global to wrap the way the browser half wraps `fetch`, so each
client needs the plugin. With another HTTP library, send
`Trail.currentTraceparent()` as the `traceparent` header and `Trail.session` as
`X-Trail-Session`, then call `Trail.request(...)` when it finishes.

## A server with its own certificate

On the JVM, desktop and Android, batches can use the certificate check your HTTP
client already has. It is for servers with a self-signed certificate on sites
that have no CA of their own:

```kotlin
import com.griffinwebnet.shtrail.sslContext

Trail.init {
    endpoint = "https://192.168.1.20/api/v1/events"
    sslContext = pinned.sslContext   // only this server's certificate passes
}
```

Use a trust manager that knows the certificate to expect. One that accepts
anything would hand the trail, and the `token`, to whoever answers. If the check
refuses, the events stay queued and nothing is sent.

The host name is checked as well. On the desktop an `X509ExtendedTrustManager` is
given the connection and decides that for itself, so a pinned certificate can be
enough. Android always checks the name.

## Manual detail

```kotlin
Trail.navigated("user/{id}")
Trail.step("checkpoint.scan", outcome = "SCAN_REJECTED_OUT_OF_RANGE", fields = mapOf("metres" to 140))
Trail.log(EventType.PERMISSION, outcome = "PERMISSION_DENIED_CAMERA")
Trail.error(e, target = "sync")
```

Pass `navigated` the route pattern, not the filled-in route, or the arguments
end up in the log.

`Trail.startInteraction()` starts a new trace for input that is not a press, a
hardware scanner for instance. Requests in the next five seconds join it.

## Live tailing

`Trail.debug()` mirrors every event to stdout, which is Logcat on Android, the
Xcode console on iOS and the console in a browser.

## Behaviour under stress

The same as the browser half: 20 events or 10 seconds, a 500-event buffer that
drops oldest and reports the count, failed batches re-queued, nothing thrown
into the app.

- **Crashes** are recorded as `ui.error APP_CRASHED` and sent before the app
  goes down. This is the one place it waits, 1.5 seconds at most. The previous
  handler still runs, so Crashlytics and friends are unaffected. A web page
  survives its errors, so there it is `UNCAUGHT` and nothing waits. On iOS this
  covers Kotlin exceptions; crashes in Swift or native code need a crash reporter.
- **Quitting** sends what is queued first, under the same limit.
- **The buffer is in memory.** If the OS kills the app while it is offline,
  what had not been sent is lost.
- **Minified builds** report minified class names and stack frames.

## Options

| Option | Default | Notes |
| --- | --- | --- |
| `endpoint` | none | required, absolute except on the web |
| `app` | `""` | names the emitter when several report to one trail |
| `enabled` | `true` | |
| `token` | `null` | bearer token for the batch request itself |
| `ignorePaths` | `[]` | prefixes not logged; the endpoint is always excluded |
| `captureCrashes` | `true` | |
| `sslContext` | `null` | JVM only: the app's own certificate check for the batch request |
