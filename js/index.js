// sh-trail, the browser half.
//
// The server can only ever see requests. This records what the user did
// *between* them, and stitches the two together: a press starts a trace, the
// fetch it causes inherits that trace via the W3C traceparent header, and the
// server continues it. One grep spans the whole story.
//
// Instrumentation is structural, not per-component:
//
//   * one delegated listener on the document captures every interaction,
//     including elements that did not exist when it was attached;
//   * fetch is wrapped once, so every call is correlated, including calls
//     made by libraries you did not write.
//
// Rules, in order of how annoying it is if you break them:
//   1. Never break the app. Swallow everything. Telemetry that takes down
//      the software is worse than no telemetry, obviously.
//   2. Never block.
//   3. Never grow forever. Buffer is capped and tells you what it threw away.
//      A silent gap is worse than no data at all, because you'll trust it.

const MAX_BUFFER = 500 // events retained while offline
const FLUSH_AT = 20 // flush once this many have queued
const FLUSH_MS = 10_000 // ...or after this long, whichever comes first

// How long a click keeps claiming the requests that follow it.
// 5s is a guess. It's long enough for a click that fans out into four calls,
// short enough that a poll 30s later doesn't get blamed on a button nobody
// pressed. Tune it if it turns out to be wrong.
const INTERACTION_MS = 5_000

const KNOWN_TYPES = new Set([
  'ui.press',
  'ui.nav',
  'ui.submit',
  'ui.error',
  'ui.permission',
  'ui.step',
  'api.call',
  'app.lifecycle',
])

const config = {
  endpoint: '/api/v1/events',
  app: '',
  enabled: true,
  credentials: 'same-origin',
  instrumentFetch: true,
  captureInteractions: true,
  getToken: null,
  // Paths whose requests are not themselves logged. The endpoint is always
  // excluded, or flushing would log a call that produces another flush.
  ignorePaths: [],
}

// Snapshot of the shipped defaults, taken before anyone calls init().
// resetForTest() restores from this; see the note there for why that matters.
const configDefaults = { ...config }

let buffer = []
let dropped = 0
let seq = 0
let timer = null
let installed = false
let debugOn = false
let realFetch = null

// ------------------------------------------------------------------ ids

function randomHex(bytes) {
  const a = new Uint8Array(bytes)
  const c = globalThis.crypto
  if (c && typeof c.getRandomValues === 'function') {
    c.getRandomValues(a)
  } else {
    // Correlation only needs to be unique within a log retention window; a
    // missing crypto API is not worth throwing over.
    for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256)
  }
  return Array.from(a, (b) => b.toString(16).padStart(2, '0')).join('')
}

const newTraceId = () => randomHex(16) // 32 hex, W3C trace-id
const newSpanId = () => randomHex(8) // 16 hex, W3C span-id

const formatTraceparent = (traceId, spanId) => `00-${traceId}-${spanId}-01`

// One id per app launch, tying together events emitted before anyone signed in.
const sessionId = randomHex(6)

export function clientSession() {
  return sessionId
}

// ------------------------------------------------------- interaction trace

// The current user interaction. Requests that happen while it is live join its
// trace, which is what makes "this button caused these four calls" visible.
let interaction = null

function startInteraction() {
  interaction = { traceId: newTraceId(), spanId: newSpanId(), at: now() }
  return interaction
}

function currentInteraction() {
  if (interaction && now() - interaction.at < INTERACTION_MS) return interaction
  return null
}

/** The traceparent a request should carry, starting a trace if none is live. */
export function currentTraceparent() {
  const active = currentInteraction() || startInteraction()
  return formatTraceparent(active.traceId, active.spanId)
}

function now() {
  return typeof performance !== 'undefined' && performance.now
    ? performance.now()
    : Date.now()
}

// ------------------------------------------------------------------ config

export function init(options = {}) {
  Object.assign(config, options)
  install()
  return api
}

export function configure(options = {}) {
  Object.assign(config, options)
}

/**
 * Mirror every event to the console as it happens.
 *
 * Settable from DevTools mid-session via `window.__trail.debug(true)`, the
 * point is to watch a user's actions live while they reproduce a problem,
 * without a redeploy or a page reload.
 */
export function debug(on = true) {
  debugOn = Boolean(on)
  return debugOn
}

export function debugging() {
  return debugOn
}

// ------------------------------------------------------------------ record

function currentScreen() {
  if (typeof globalThis.location === 'undefined') return ''
  return globalThis.location.pathname || '/'
}

/**
 * Record something that happened.
 *
 * @param {string} type   one of the known event types
 * @param {object} fields screen/target/label/outcome/traceparent are promoted
 *                        to their own columns; anything else is passed through
 */
export function log(type, fields = {}) {
  if (!config.enabled) return
  try {
    const { screen, target, label, outcome, traceparent, ...rest } = fields
    seq += 1
    const event = {
      seq,
      type: KNOWN_TYPES.has(type) ? type : 'ui.step',
      screen: screen ?? currentScreen(),
      target: target ?? '',
      label: label ?? '',
      outcome: outcome ?? '',
      traceparent: traceparent ?? currentTraceparent(),
      fields: rest,
    }

    if (debugOn) mirror(event)

    if (buffer.length >= MAX_BUFFER) {
      buffer.shift() // drop oldest: the recent past explains the present
      dropped++
    }
    buffer.push(event)

    if (buffer.length >= FLUSH_AT) flush()
    else schedule()
  } catch {
    // Telemetry must never surface an error to the app.
  }
}

/** Record a named sub-step with an outcome code, for high-value flows. */
export function step(name, fields = {}) {
  log('ui.step', { ...fields, label: name })
}

function mirror(event) {
  const trace = (event.traceparent || '').slice(3, 11)
  const bits = [`%c${event.type}`, 'color:#87724F;font-weight:600', `trace=${trace}`]
  if (event.target) bits.push(`id=${event.target}`)
  if (event.label) bits.push(`"${event.label}"`)
  if (event.outcome) bits.push(event.outcome)
  const extra = Object.keys(event.fields).length ? event.fields : ''
  // eslint-disable-next-line no-console
  console.log(...bits, extra)
}

// ------------------------------------------------------------------ flush

function schedule() {
  if (timer !== null || typeof globalThis.setTimeout === 'undefined') return
  timer = globalThis.setTimeout(() => {
    timer = null
    flush()
  }, FLUSH_MS)
}

/**
 * Send whatever has queued.
 *
 * @param {{beacon?: boolean}} opts beacon uses sendBeacon, which survives the
 *   page being backgrounded or closed but cannot set headers, so the session
 *   id also travels in the body, and the server reads it from there.
 * @returns {Promise<void>} never rejects
 */
export function flush({ beacon = false } = {}) {
  if (timer !== null) {
    globalThis.clearTimeout(timer)
    timer = null
  }
  if (buffer.length === 0) return Promise.resolve()

  const sending = buffer
  const sendingDropped = dropped
  buffer = []
  dropped = 0

  const payload = JSON.stringify({
    session: sessionId,
    app: config.app,
    dropped: sendingDropped,
    events: sending,
  })

  if (beacon && typeof navigator !== 'undefined' && navigator.sendBeacon) {
    try {
      navigator.sendBeacon(config.endpoint, new Blob([payload], { type: 'application/json' }))
    } catch {
      // The page is going away; there is nothing useful left to do.
    }
    return Promise.resolve()
  }

  const send = realFetch || globalThis.fetch
  if (typeof send !== 'function') return Promise.resolve()

  const headers = { 'Content-Type': 'application/json', 'X-Trail-Session': sessionId }
  return Promise.resolve()
    .then(() => config.getToken?.())
    .then((token) => {
      if (token) headers.Authorization = `Bearer ${token}`
      // Deliberately the unwrapped fetch: routing this through the patched one
      // would log an api.call for every flush, which would trigger a flush.
      return send.call(globalThis, config.endpoint, {
        method: 'POST',
        credentials: config.credentials,
        headers,
        body: payload,
        keepalive: true,
      })
    })
    .catch(() => {
      requeue(sending, sendingDropped)
    })
    // Yes, a catch and then a two-arm then. It looks redundant. It isn't.
    //
    // Everything calls flush() and walks away without awaiting it (click
    // handlers, the visibility listener, a boundary that's mid-crash). So if
    // this promise ever rejects it lands as an unhandled rejection in
    // somebody else's app, which is rule 1 up top, broken by the logger.
    // And requeue() can throw: it's doing arithmetic on shared state.
    // Static analysis caught this one before a human did. Not proud of it.
    .then(
      () => undefined,
      () => undefined,
    )
}

function requeue(events, alreadyDropped) {
  dropped += alreadyDropped
  const room = MAX_BUFFER - buffer.length
  if (room <= 0) {
    dropped += events.length
    return
  }
  let keep = events
  if (events.length > room) {
    dropped += events.length - room
    keep = events.slice(-room) // keep the most recent
  }
  buffer = keep.concat(buffer)
  schedule()
}

// -------------------------------------------------------------- delegation

// Elements a user meaningfully interacts with. Walking up to the nearest one
// means a click on the <svg> inside a button is still attributed to the button.
const ACTIONABLE = 'a,button,input,select,textarea,summary,[role="button"],[role="link"],[role="tab"],[role="menuitem"],[data-trail]'

/**
 * Work out what to call this thing in the log.
 *
 * Order matters. data-trail wins because somebody chose it on purpose. Visible
 * text beats an id: `label="Sign in with badge QR"` tells you something,
 * `id=btn-7` tells you nothing at 2am.
 *
 * TODO: shadow DOM. closest() won't cross the boundary, so a control inside a
 * web component comes back as whatever host element it's sitting in. Nobody's
 * hit this yet.
 */
function identify(el) {
  const label =
    el.getAttribute?.('data-trail') ||
    el.getAttribute?.('aria-label') ||
    textOf(el) ||
    el.getAttribute?.('name') ||
    el.getAttribute?.('title') ||
    ''
  const target = el.id || el.getAttribute?.('data-trail') || el.getAttribute?.('name') || ''
  return { target, label }
}

function textOf(el) {
  const t = (el.textContent || '').replace(/\s+/g, ' ').trim()
  return t.length > 80 ? `${t.slice(0, 80)}…` : t
}

function onInteraction(type) {
  return (e) => {
    try {
      const el = e.target?.closest?.(ACTIONABLE)
      if (!el) return
      // A user action starts a new trace; the requests it causes join it.
      startInteraction()
      const { target, label } = identify(el)
      log(type, {
        target,
        label,
        tag: el.tagName?.toLowerCase(),
        disabled: el.disabled ? true : undefined,
      })
    } catch {
      // Never interfere with the interaction itself.
    }
  }
}

// ------------------------------------------------------------- fetch patch

function isIgnored(url) {
  try {
    const path = new URL(url, globalThis.location?.href ?? 'http://localhost').pathname
    if (path === new URL(config.endpoint, globalThis.location?.href ?? 'http://localhost').pathname) {
      return true
    }
    return config.ignorePaths.some((p) => path.startsWith(p))
  } catch {
    return false
  }
}

/**
 * Monkey-patch fetch. Yes, monkey-patch. I know.
 *
 * The alternative is asking every call site to opt in, which works right up
 * until someone forgets, and then the one request you actually needed to see
 * is the one that isn't there. Same argument as wrapping the router instead of
 * the handler.
 *
 * Bonus: it catches requests from libraries you didn't write and can't edit.
 * react-query, SDKs, whatever. A wrapper around your own api client never
 * would.
 */
function patchFetch() {
  if (realFetch || typeof globalThis.fetch !== 'function') return
  realFetch = globalThis.fetch

  globalThis.fetch = function trailFetch(input, options = {}) {
    let url = ''
    try {
      url = typeof input === 'string' ? input : (input?.url ?? '')
    } catch {
      url = ''
    }
    if (!config.enabled || isIgnored(url)) {
      return realFetch.call(this, input, options)
    }

    const traceparent = currentTraceparent()
    const method = (options.method || input?.method || 'GET').toUpperCase()
    const started = Date.now()

    let opts = options
    try {
      const headers = new Headers(options.headers || input?.headers || undefined)
      headers.set('traceparent', traceparent)
      headers.set('X-Trail-Session', sessionId)
      opts = { ...options, headers }
    } catch {
      // Exotic input; send it untouched rather than failing the request.
    }

    return realFetch.call(this, input, opts).then(
      (res) => {
        log('api.call', {
          traceparent,
          target: pathOf(url),
          method,
          status: res.status,
          ms: Date.now() - started,
        })
        return res
      },
      (err) => {
        // fetch rejects only when no response arrived, offline, DNS, refused.
        log('api.call', {
          traceparent,
          target: pathOf(url),
          method,
          status: 0,
          outcome: 'NETWORK_UNREACHABLE',
          ms: Date.now() - started,
          error: String(err?.message ?? err),
        })
        throw err
      },
    )
  }
}

function pathOf(url) {
  try {
    return new URL(url, globalThis.location?.href ?? 'http://localhost').pathname
  } catch {
    return String(url)
  }
}

// ------------------------------------------------------------------ install

function install() {
  if (installed || typeof globalThis.addEventListener === 'undefined') return
  installed = true

  if (config.captureInteractions && typeof document !== 'undefined') {
    // Capture phase, on the document: fires before any handler that might
    // stop propagation, and covers elements added later.
    document.addEventListener('click', onInteraction('ui.press'), true)
    document.addEventListener('submit', onInteraction('ui.submit'), true)
  }

  if (config.instrumentFetch) patchFetch()

  globalThis.addEventListener('error', (e) => {
    log('ui.error', { label: e?.message ?? 'error', source: e?.filename, line: e?.lineno })
  })
  globalThis.addEventListener('unhandledrejection', (e) => {
    log('ui.error', { label: String(e?.reason?.message ?? e?.reason ?? 'unhandled rejection') })
  })

  // visibilitychange, not unload. Android will happily freeze or kill a
  // backgrounded WebView without firing unload at all, and then whatever was
  // sitting in the buffer is just gone.
  globalThis.addEventListener('visibilitychange', () => {
    if (globalThis.document?.visibilityState === 'hidden') {
      log('app.lifecycle', { target: 'background' })
      flush({ beacon: true })
    }
  })
  globalThis.addEventListener('pagehide', () => flush({ beacon: true }))
  globalThis.addEventListener('online', () => {
    log('app.lifecycle', { target: 'online' })
    flush()
  })
  globalThis.addEventListener('offline', () => log('app.lifecycle', { target: 'offline' }))

  log('app.lifecycle', { target: 'start', app: config.app })

  // Reachable from DevTools without an import, which is the entire point of
  // the live mirror.
  globalThis.__trail = api
}

/**
 * Test seam: drop queued state, restore config, detach.
 *
 * Config gets reset too, and that is not incidental. init() merges into a
 * module-level object, so one test setting enabled:false or instrumentFetch:
 * false used to poison every test that ran after it. Took an embarrassing
 * amount of squinting at "why does everything below line 200 fail" to spot.
 */
export function resetForTest() {
  for (const k of Object.keys(config)) delete config[k]
  Object.assign(config, configDefaults)
  buffer = []
  dropped = 0
  seq = 0
  interaction = null
  if (timer !== null) {
    globalThis.clearTimeout(timer)
    timer = null
  }
  if (realFetch) {
    globalThis.fetch = realFetch
    realFetch = null
  }
  installed = false
  debugOn = false
}

export const api = {
  init,
  configure,
  log,
  step,
  flush,
  debug,
  debugging,
  clientSession,
  currentTraceparent,
  resetForTest,
}

export const trail = api
export default api
