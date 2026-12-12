# Kotlin integration

| Module | For | Since |
| --- | --- | --- |
| `sh-trail-core` | the client, standard library only | 0.2.0 |
| `sh-trail-ktor` | correlating Ktor requests | 0.2.0 |

Both run on Android and the desktop JVM.

## Install

Not on Maven Central, for the same reason the browser half is not on npm: one
less account to own. Check the repo out at a tag, a submodule is the easy way,
and let Gradle build it:

```sh
git submodule add https://github.com/griffinwebnet/sh-trail third_party/sh-trail
git -C third_party/sh-trail checkout v0.2.0
```

```kotlin
// settings.gradle.kts
includeBuild("third_party/sh-trail/kotlin")

// build.gradle.kts
implementation("com.github.griffinwebnet.sh-trail:sh-trail-core")
implementation("com.github.griffinwebnet.sh-trail:sh-trail-ktor")
```

Built with Kotlin 2.5 and Ktor 3.6.

## Startup

Once, as early as possible. On Android that is `Application.onCreate`:

```kotlin
Trail.init {
    endpoint = "https://api.example.com/api/v1/events"
    app = "my-app"
    token = { tokens.current() }     // optional, called off the main thread
}
```

On the server it is the same `ingest.Handler` the browser uses.

## Requests

```kotlin
val client = HttpClient { install(TrailHttp) }
```

Every request gets `traceparent`, joins the interaction that caused it, and is
recorded with its status and duration. A cancelled request is not recorded as a
failure, leaving a screen is not an outage.

There is no global to wrap the way the browser half wraps `fetch`, so each
client needs the plugin. With another HTTP library, send
`Trail.currentTraceparent()` as the `traceparent` header and `Trail.session` as
`X-Trail-Session`, then call `Trail.request(...)` when it finishes.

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

`Trail.debug()` mirrors every event to stdout, which is Logcat on Android.

## Behaviour under stress

The same as the browser half: 20 events or 10 seconds, a 500-event buffer that
drops oldest and reports the count, failed batches re-queued, nothing thrown
into the app.

- **Crashes** are recorded as `ui.error APP_CRASHED` and sent before the app
  goes down. This is the one place it waits, 1.5 seconds at most. The previous
  handler still runs, so Crashlytics and friends are unaffected.
- **The buffer is in memory.** If the OS kills the app while it is offline,
  what had not been sent is lost.
- **Minified builds** report minified class names and stack frames.

## Options

| Option | Default | Notes |
| --- | --- | --- |
| `endpoint` | none | required, absolute |
| `app` | `""` | names the emitter when several report to one trail |
| `enabled` | `true` | |
| `token` | `null` | bearer token for the batch request itself |
| `ignorePaths` | `[]` | prefixes not logged; the endpoint is always excluded |
| `captureCrashes` | `true` | |
