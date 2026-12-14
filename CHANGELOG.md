# Changelog

0.2 is the Kotlin line. Each piece of it lands as its own patch release, so a
platform can be used as soon as it works rather than when all of them do.

## Unreleased

- `sslContext` on the JVM: batches can use the app's own certificate check, for
  servers with a self-signed certificate.
- `TrailHttp` records requests that ran into `HttpTimeout`. Ktor cancels those,
  so they were taken for somebody leaving the screen.

## 0.2.4

- iOS, device and Apple silicon simulator: client, Ktor plugin and Compose
  capture. **Compiled but not yet run on a device or simulator**; it was written
  on Linux, which can do the first and not the second. Like the web, the Compose
  part relies on an internal of Compose 1.12.
- Stack traces from native builds start where the error was thrown, not in the
  exception's constructors.
- `shtrail-check --kotlin` knows `NSURLSession`.

## 0.2.3

- The web, `wasmJs` and `js`: client, Ktor plugin and Compose capture. The
  Compose part relies on an internal of Compose 1.12, see docs/kotlin.md.
- Uncaught errors that do not end the app, which is all of them on the web, are
  recorded as `UNCAUGHT` rather than `APP_CRASHED`.

## 0.2.2

- Compose on desktop: the same `TrailRoot`, once per window.
- The queue is sent when a desktop app quits, instead of going with it.
- Every platform: a press counts when you let go of the control you pressed,
  which is what the controls themselves do. A finger that moved a little used to
  lose the press. Right and middle clicks are no longer presses.
- `CAPTURE_UNAVAILABLE` is recorded if a window cannot be read.
- `shtrail-check --kotlin` knows `Window` and `DialogWindow`.

## 0.2.1

- Compose on Android: `TrailRoot` records every press from one place,
  `Modifier.trail` names a control, `Modifier.trailCapture` covers dialogs and
  `TrailScreen` records navigation.
- `shtrail-check --kotlin`.

## 0.2.0

- Kotlin client: `Trail`, standard library only. Batching, offline retry, crash
  capture and the same wire format as the browser half.
- `TrailHttp`, a Ktor plugin that puts `traceparent` on every request and
  records the result.

No changes to the Go module or the npm package.

## 0.1.0

- Go module, browser package, React adapter and `shtrail-check`.
