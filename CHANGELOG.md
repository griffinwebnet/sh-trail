# Changelog

0.2 is the Kotlin line. Each piece of it lands as its own patch release, so a
platform can be used as soon as it works rather than when all of them do.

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
