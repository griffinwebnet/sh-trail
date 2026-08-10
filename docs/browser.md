# Browser integration

## Startup

One call, at the composition root, before anything renders:

```js
import { trail } from 'sh-trail'

trail.init({ endpoint: '/api/v1/events', app: 'my-console' })
```

That attaches a delegated listener and wraps `fetch`. No component needs
changing, and nothing needs changing when components are added.

Cross-origin apps, a Capacitor WebView, a separately-hosted SPA, need an
absolute endpoint:

```js
trail.init({
  endpoint: `${import.meta.env.VITE_API_BASE_URL}/events`,
  app: 'my-guard-app',
  credentials: 'omit',
  getToken: async () => (await Preferences.get({ key: 'token' })).value,
})
```

## What is captured automatically

| Event | From |
| --- | --- |
| `ui.press`, `ui.submit` | one capture-phase listener on `document` |
| `api.call` | the wrapped `fetch`, with status and duration |
| `ui.error` | `window.onerror` and `unhandledrejection` |
| `app.lifecycle` | background, foreground, online, offline |

Client-side navigation and React render errors are the two things a DOM
listener cannot see, so the React adapter covers them, see below.

## How controls are identified

In order: `data-trail` → `aria-label` → visible text → `name` → `title`.

Visible text beats a generated id on purpose: `label="Sign in with badge QR"`
is worth far more in a trail than `id=btn-7`. Give icon-only controls an
explicit name, or they arrive unidentifiable:

```jsx
<button data-trail="refresh" onClick={reload}><RefreshIcon /></button>
```

The coverage checker reports controls with nothing to name them, so this is
enforced rather than remembered.

## Correlation

A click starts a trace. Requests made in the next five seconds join it, which
is what makes "this button caused these four calls" visible. Each request
carries `traceparent`, the server continues it, and the whole thing shares one
id.

Nothing is required at a call site, including for requests made by libraries
you did not write, which is the main reason `fetch` is wrapped rather than
wrapping your own API client.

## Live tailing

```js
__trail.debug(true)
```

Typed straight into DevTools, mid-session, no redeploy and no reload. Every
event is mirrored to the console as it happens while still being batched to the
server. This is the workflow for "stay on the call and watch what they actually
click".

`trail.debug(false)` stops it.

## Manual detail

```js
trail.step('checkpoint.scan', { outcome: 'SCAN_REJECTED_OUT_OF_RANGE', metres: 140 })
trail.log('ui.permission', { outcome: 'PERMISSION_DENIED_CAMERA' })
```

Use it where "a click happened" is not enough, the outcome of a scan, a
refused permission, a validation failure the user cannot see.

## React

```jsx
import { trail } from 'sh-trail'
import { TrailBoundary, useRouteLogging } from 'sh-trail/react'
import { useLocation } from 'react-router-dom'

trail.init({ endpoint: '/api/v1/events', app: 'my-console' })

createRoot(el).render(
  <TrailBoundary boundary="root" fallback={(msg) => <Oops message={msg} />}>
    <BrowserRouter><App /></BrowserRouter>
  </TrailBoundary>,
)

function App() {
  useRouteLogging(useLocation())   // client-side nav fires no page load
  ...
}
```

`TrailBoundary` records render crashes as `ui.error` with the component stack
and flushes immediately, a crashing app may never reach the batch timer.
Without it a thrown error unmounts the tree and the user sees a blank page,
which is the worst possible bug report because it carries no information.

The adapter is optional. The core is plain DOM and works in any framework, or
none.

## Behaviour under stress

- **Batched**, 20 events or 10 seconds, whichever first.
- **Capped**, a 500-event ring buffer. Overflow drops oldest and reports the
  count, because a gap the reader cannot see is worse than no data.
- **Offline-tolerant**, a failed flush re-queues rather than discarding.
- **Survives backgrounding**, `visibilitychange` and `pagehide` flush via
  `sendBeacon`. Android may kill a backgrounded WebView without firing
  `unload`, so a batch still in memory would simply be lost.
- **Never throws.** Every failure is swallowed. Telemetry that takes down a
  user's session is worse than no telemetry.

## Options

| Option | Default | Notes |
| --- | --- | --- |
| `endpoint` | `/api/v1/events` | absolute for cross-origin apps |
| `app` | `''` | names the emitter when several report to one trail |
| `enabled` | `true` | |
| `credentials` | `'same-origin'` | `'omit'` for token-authenticated apps |
| `instrumentFetch` | `true` | turning this off gives up automatic correlation |
| `captureInteractions` | `true` | |
| `getToken` | `null` | for the batch request itself |
| `ignorePaths` | `[]` | prefixes not logged; the endpoint is always excluded |
