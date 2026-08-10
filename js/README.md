# sh-trail

The browser half of [sh-trail](https://github.com/griffinwebnet/sh-trail). Pairs
with the Go module in the same repo, though it works on its own against any
backend that accepts the batch format.

Zero dependencies. One delegated listener and a wrapped `fetch` do the work, so
no component ever has to know it's being instrumented.

```sh
npm install github:griffinwebnet/sh-trail#v0.1.0
```

Not published to the npm registry. It installs straight from the tag, which is
one less account to own and one less thing that can drift out of step with the
Go half.

## Use it

```js
import { trail } from 'sh-trail'

trail.init({ endpoint: '/api/v1/events', app: 'my-console' })
```

That's the whole setup. From here on:

- every click and submit is recorded, identified by `data-trail`, `id`,
  `aria-label` or visible text
- every `fetch` carries a W3C `traceparent` and is attributed to the
  interaction that caused it, **including calls made by libraries you didn't
  write**
- window errors and unhandled rejections become `ui.error`
- batches flush at 20 events or every 10s, and survive backgrounding via
  `sendBeacon`

## Watch it live

```js
__trail.debug(true)
```

Typed into DevTools, mid-session, no redeploy and no reload. Every event
mirrors to the console as it happens while still batching to the server. This
is the "stay on the call and watch what they actually click" workflow.

## When a click isn't enough

```js
trail.step('checkpoint.scan', { outcome: 'SCAN_REJECTED_OUT_OF_RANGE', metres: 140 })
```

## React

```jsx
import { TrailBoundary, useRouteLogging } from 'sh-trail/react'
```

`useRouteLogging(useLocation())` records navigation, which a DOM listener can't
see. `TrailBoundary` turns a render crash into a `ui.error` with the component
stack and flushes it immediately, instead of the user getting a blank page and
you getting nothing.

The adapter is optional. The core is plain DOM and works in any framework, or
none at all.

## Give icon-only buttons a name

Identity resolves `data-trail` → `aria-label` → visible text → `name` → `title`.
A button containing only an SVG has none of those:

```jsx
<button data-trail="refresh" onClick={reload}><RefreshIcon /></button>
```

The Go half ships `shtrail-check`, which fails a build on controls it can't
name, so this is enforced rather than remembered.

## Options

| Option | Default | |
| --- | --- | --- |
| `endpoint` | `/api/v1/events` | absolute for cross-origin apps |
| `app` | `''` | names the emitter when several report to one trail |
| `enabled` | `true` | |
| `credentials` | `'same-origin'` | `'omit'` for token-authenticated apps |
| `instrumentFetch` | `true` | off gives up automatic correlation |
| `captureInteractions` | `true` | |
| `getToken` | `null` | for the batch request itself |
| `ignorePaths` | `[]` | prefixes not logged; the endpoint is always excluded |

TypeScript types ship as hand-written `.d.ts` — full types, no build step.

## It will not break your app

Three rules the module keeps, and there are tests for all of them:

1. **Never break the app.** Every failure is swallowed. `flush()` cannot reject.
2. **Never block.** Buffered and batched.
3. **Never grow forever.** 500-event ring buffer that reports what it dropped,
   because a silent gap is worse than no data — you'd trust it.

## Tests

```sh
npm test    # node --test, no runner, no config
```

The DOM is a ~90-line stub in `test/`, which is not shipped. Same arbitrary
decision reasons as the rest of the package: it has zero dependencies, so its
tests get zero dependencies too.

## Docs

Full guides live in the repo: [browser](../docs/browser.md),
[Go](../docs/go.md), [coverage checking](../docs/checker.md).

## Licence

MIT. Copyright (c) 2026 Stinger Networks, Inc.

Anything goes, personal or commercial, fork and rename included. Keep the
LICENSE file with it and you have met the only condition.

One request, not a requirement: if your app has an open source attributions
screen or a third-party licences page, list the audit trailing component there
with a link back to the repo. It is how anyone else with the same problem finds
out this exists.
