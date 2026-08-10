// Tests for the browser half.
//
// `node --test js/test` and that's it. No runner, no transform, no config.
// The module has zero dependencies so its tests do too, for the same
// arbitrary decision reasons. lol.
//
// The DOM comes from ./dom-stub.js, which is roughly six browser APIs in a
// trenchcoat. See the note at the top of that file.
//
// Not covered here: js/react. Testing a component needs React, React is a
// dependency, and this file is the hill that decision died on. The React
// adapter is thin (a hook that calls log(), a boundary that calls log() and
// flush()) and both of those are covered below. My usual development stack is
// Go + React (Nginx + Postgres/SQLite) and I built this logger for me so it
// uses what I use. The joy of this being open source now is you can feel free
// to fork and mod it for your own stack if you wish and if a merge extends this
// usefully without breaking my personal workflow I'd be happy to merge in changes.


// Must come first: it installs the fake DOM that index.js reads while it
// initialises. See the note in that file; the order of these imports matters.
import './setup-globals.js'
import * as trail from '../index.js'

import { test } from 'node:test'
import assert from 'node:assert/strict'

import {
  installDOM,
  dispatch,
  el,
  clickOn,
  stubFetch,
  beacons,
  setPath,
  setVisibility,
} from './dom-stub.js'

const ENDPOINT = '/api/v1/events'

/**
 * Fresh module state plus a fetch recorder.
 *
 * resetForTest() clears the buffer, timer and fetch patch and lets init() run
 * again. It does not reset the session id, which is deliberate: one per app
 * launch, and a test process is one launch.
 */
function setup(options = {}) {
  trail.resetForTest()
  installDOM()
  const calls = stubFetch(options.fetch ?? {})
  trail.init({ endpoint: ENDPOINT, app: 'test', ...options.init })
  return calls
}

/** Let any in-flight promise chain finish. flush() is deliberately not
 *  awaited by its callers, so a test that wants to see the result has to. */
const settle = () => new Promise((r) => setTimeout(r, 0))

/**
 * Flush and read back everything that was sent.
 *
 * Two bits of bookkeeping. Only POSTs to the endpoint are batches: once fetch
 * is instrumented, `calls` also contains whatever the test itself requested,
 * and those have no body to parse. And init() always emits an app.lifecycle
 * "start", which is noise in every assertion here.
 */
async function drain(calls) {
  await trail.flush()
  const bodies = calls.filter((c) => c.url === ENDPOINT).map((c) => JSON.parse(c.options.body))
  const events = bodies
    .flatMap((b) => b.events)
    .filter((e) => !(e.type === 'app.lifecycle' && e.target === 'start'))
  return {
    events,
    dropped: bodies.reduce((n, b) => n + (b.dropped || 0), 0),
    session: bodies.at(-1)?.session,
    app: bodies.at(-1)?.app,
    batches: bodies.length,
  }
}

// ---------------------------------------------------------------- identity

test('session id is stable and looks like an id', () => {
  const a = trail.clientSession()
  assert.match(a, /^[0-9a-f]{12}$/)
  assert.equal(a, trail.clientSession(), 'session id changed mid-launch')
})

test('traceparent is valid W3C and reuses the live interaction', () => {
  setup()
  const first = trail.currentTraceparent()

  assert.match(first, /^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/)
  assert.equal(trail.currentTraceparent(), first, 'a second call started a new trace')
})

test('a click starts a new trace so its requests hang off it', () => {
  setup()
  const before = trail.currentTraceparent()

  dispatch('document', 'click', clickOn(el({ id: 'go', text: 'Go' })))

  assert.notEqual(trail.currentTraceparent(), before, 'the click did not start a trace')
})

// ------------------------------------------------------------- delegation

test('a press is captured with no per-component wiring', async () => {
  const calls = setup()
  dispatch('document', 'click', clickOn(el({ id: 'btn-signin', text: 'Sign in' })))

  const { events } = await drain(calls)
  const press = events.find((e) => e.type === 'ui.press')

  assert.ok(press, `no ui.press in ${JSON.stringify(events.map((e) => e.type))}`)
  assert.equal(press.target, 'btn-signin')
  assert.equal(press.label, 'Sign in')
})

test('label precedence: data-trail > aria-label > text > name > title', async () => {
  const cases = [
    { name: 'data-trail wins outright', node: el({ text: 'Text', attrs: { 'data-trail': 'chosen', 'aria-label': 'Aria' } }), want: 'chosen' },
    { name: 'aria-label beats text', node: el({ text: 'Text', attrs: { 'aria-label': 'Aria' } }), want: 'Aria' },
    { name: 'visible text beats name', node: el({ text: 'Sign in', attrs: { name: 'submit' } }), want: 'Sign in' },
    { name: 'name when there is no text', node: el({ attrs: { name: 'email' } }), want: 'email' },
    { name: 'title last', node: el({ attrs: { title: 'Tooltip' } }), want: 'Tooltip' },
  ]

  for (const c of cases) {
    const calls = setup()
    dispatch('document', 'click', clickOn(c.node))
    const { events } = await drain(calls)
    const press = events.find((e) => e.type === 'ui.press')
    assert.equal(press.label, c.want, c.name)
  }
})

test('a click on an icon is attributed to the button around it', async () => {
  const button = el({ id: 'btn-refresh', attrs: { 'data-trail': 'refresh' } })
  const icon = el({ tag: 'svg', closest: button })

  const calls = setup()
  dispatch('document', 'click', clickOn(icon))

  const { events } = await drain(calls)
  const press = events.find((e) => e.type === 'ui.press')
  assert.equal(press.label, 'refresh')
})

test('a click on nothing interactive is ignored', async () => {
  const calls = setup()
  dispatch('document', 'click', clickOn(el({ tag: 'div', closest: null })))

  const { events } = await drain(calls)
  assert.equal(events.filter((e) => e.type === 'ui.press').length, 0)
})

test('long label text is truncated rather than shipped whole', async () => {
  const calls = setup()
  dispatch('document', 'click', clickOn(el({ text: 'x'.repeat(500) })))

  const { events } = await drain(calls)
  const press = events.find((e) => e.type === 'ui.press')
  assert.ok(press.label.length <= 81, `label was ${press.label.length} chars`)
  assert.ok(press.label.endsWith('…'))
})

test('form submits are captured too', async () => {
  const calls = setup()
  dispatch('document', 'submit', clickOn(el({ tag: 'form', id: 'login-form' })))

  const { events } = await drain(calls)
  assert.ok(events.some((e) => e.type === 'ui.submit'))
})

// A listener that throws would break the click it was observing. Rule 1.
test('a broken element cannot break the interaction', () => {
  setup()
  const hostile = {
    get closest() {
      throw new Error('boom')
    },
  }
  assert.doesNotThrow(() => dispatch('document', 'click', { target: hostile }))
})

// ------------------------------------------------------------------- log

test('screen defaults to the current path', async () => {
  const calls = setup()
  setPath('/dashboard')
  trail.log('ui.press', { target: 'x' })

  const { events } = await drain(calls)
  assert.equal(events[0].screen, '/dashboard')
})

test('unknown event types are normalised, not passed through', async () => {
  const calls = setup()
  trail.log('http.out', { target: 'x' })

  const { events } = await drain(calls)
  assert.equal(events[0].type, 'ui.step', 'a client event impersonated a server record type')
})

test('unrecognised fields are kept separate from the known ones', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 't', label: 'L', status: 500, custom: 'x' })

  const { events } = await drain(calls)
  const [e] = events
  assert.equal(e.target, 't')
  assert.equal(e.label, 'L')
  assert.deepEqual(e.fields, { status: 500, custom: 'x' })
})

test('step() records with an outcome code', async () => {
  const calls = setup()
  trail.step('checkpoint.scan', { outcome: 'SCAN_REJECTED_OUT_OF_RANGE', metres: 140 })

  const { events } = await drain(calls)
  assert.equal(events[0].outcome, 'SCAN_REJECTED_OUT_OF_RANGE')
  assert.equal(events[0].label, 'checkpoint.scan')
})

test('events carry a sequence number in order', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 'a' })
  trail.log('ui.press', { target: 'b' })

  const { events } = await drain(calls)
  const seqs = events.map((e) => e.seq)
  assert.deepEqual(seqs, [...seqs].sort((x, y) => x - y), 'sequence numbers are out of order')
  assert.equal(new Set(seqs).size, seqs.length, 'sequence numbers repeat')
})

test('logging is disabled by enabled:false', async () => {
  const calls = setup({ init: { enabled: false } })
  trail.log('ui.press', { target: 'x' })
  await trail.flush()
  assert.equal(calls.length, 0)
})

// --------------------------------------------------------------- buffering

// The cap only comes into play when nothing is draining the buffer, which in
// practice means a guard in a basement. With a working network the
// flush-at-20 threshold keeps it nowhere near 500.
test('an offline burst caps the buffer and says what it threw away', async () => {
  const calls = setup({ fetch: { fail: true } })
  for (let i = 0; i < 700; i++) trail.log('ui.press', { target: `t${i}` })
  await settle()

  calls.setFail(false)
  const { events, dropped } = await drain(calls)

  assert.ok(dropped > 0, '700 events with no network dropped nothing; the cap is not working')
  assert.ok(
    events.some((e) => e.target === 't699'),
    'the newest event was dropped; the buffer is discarding the wrong end',
  )
})

test('flush sends the session and app, and clears the queue', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 'x' })

  const body = await drain(calls)
  assert.equal(body.session, trail.clientSession())
  assert.equal(body.app, 'test')

  const before = calls.length
  await trail.flush()
  assert.equal(calls.length, before, 'an empty flush still sent a request')
})

test('flush posts JSON to the configured endpoint', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 'x' })
  await trail.flush()

  const [call] = calls
  assert.equal(call.url, ENDPOINT)
  assert.equal(call.options.method, 'POST')
  assert.equal(call.options.headers['Content-Type'], 'application/json')
  assert.equal(call.options.headers['X-Trail-Session'], trail.clientSession())
})

// The whole module is fire-and-forget. If flush() can reject, every call site
// becomes an unhandled rejection in somebody else's app.
test('flush never rejects, even when the network is gone', async () => {
  const calls = setup({ fetch: { fail: true } })
  trail.log('ui.press', { target: 'x' })

  await assert.doesNotReject(() => trail.flush())
  assert.ok(calls.length > 0, 'no attempt was made')
})

test('a failed flush puts the events back', async () => {
  const calls = setup({ fetch: { fail: true } })
  trail.log('ui.press', { target: 'kept' })
  await trail.flush()

  const attempts = calls.length
  assert.ok(attempts > 0, 'no attempt was made while offline')

  calls.setFail(false) // network comes back
  const { events } = await drain(calls)

  assert.ok(calls.length > attempts, 'nothing was retried; the events were dropped')
  assert.ok(
    events.some((e) => e.target === 'kept'),
    'the requeued event never arrived',
  )
})

test('a bearer token is attached when one is supplied', async () => {
  const calls = setup({ init: { getToken: () => 'tok_abc' } })
  trail.log('ui.press', { target: 'x' })
  await trail.flush()

  assert.equal(calls.at(-1).options.headers.Authorization, 'Bearer tok_abc')
})

// ------------------------------------------------------------------ fetch

test('fetch is wrapped and carries traceparent without touching call sites', async () => {
  const calls = setup()
  await globalThis.fetch('/api/v1/sites')

  const request = calls.find((c) => c.url === '/api/v1/sites')
  assert.ok(request, 'the wrapper swallowed the request')

  const tp = request.options.headers.get('traceparent')
  assert.match(tp, /^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/, 'no usable traceparent was injected')
  assert.equal(request.options.headers.get('X-Trail-Session'), trail.clientSession())
})

test('a request made during an interaction inherits that interaction trace', async () => {
  const calls = setup()
  dispatch('document', 'click', clickOn(el({ id: 'go', text: 'Go' })))
  const pressTrace = trail.currentTraceparent().split('-')[1]

  await globalThis.fetch('/api/v1/sites')

  const request = calls.find((c) => c.url === '/api/v1/sites')
  const requestTrace = request.options.headers.get('traceparent').split('-')[1]

  assert.equal(requestTrace, pressTrace, 'the click and its request landed on different traces')
})

test('an instrumented request logs api.call with its status', async () => {
  const calls = setup()
  await globalThis.fetch('/api/v1/sites')

  const { events } = await drain(calls)
  const api = events.find((e) => e.type === 'api.call')
  assert.ok(api, 'the wrapped fetch logged nothing')
  assert.equal(api.target, '/api/v1/sites')
  assert.equal(api.fields.status, 204)
  assert.equal(api.fields.method, 'GET')
})

test('a failed request is recorded as unreachable and still rejects', async () => {
  const calls = setup({ fetch: { fail: true } })

  await assert.rejects(() => globalThis.fetch('/api/v1/sites'))

  stubFetch() // restore so the flush itself can land
  const { events } = await drain(calls)
  const api = events.find((e) => e.type === 'api.call')
  assert.equal(api.outcome, 'NETWORK_UNREACHABLE')
  assert.equal(api.fields.status, 0)
})

// Otherwise flushing logs a call, which schedules a flush, which logs a call.
test('the telemetry endpoint is not itself instrumented', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 'x' })
  await trail.flush()
  await trail.flush()

  const bodies = calls.map((c) => JSON.parse(c.options.body))
  const apiCalls = bodies.flatMap((b) => b.events).filter((e) => e.type === 'api.call')
  assert.equal(apiCalls.length, 0, 'the flush logged itself')
})

test('ignorePaths suppresses noisy endpoints', async () => {
  const calls = setup({ init: { ignorePaths: ['/api/v1/health'] } })
  await globalThis.fetch('/api/v1/health')
  await globalThis.fetch('/api/v1/sites')

  const { events } = await drain(calls)
  const targets = events.filter((e) => e.type === 'api.call').map((e) => e.target)
  assert.deepEqual(targets, ['/api/v1/sites'])
})

test('instrumentFetch:false leaves fetch alone', () => {
  // Not setup(): the stub has to be installed and captured before init runs,
  // or "original" is whatever the previous test left lying around.
  trail.resetForTest()
  installDOM()
  stubFetch()
  const original = globalThis.fetch

  trail.init({ endpoint: ENDPOINT, app: 'test', instrumentFetch: false })

  assert.equal(globalThis.fetch, original, 'fetch was patched despite being told not to')
})

// --------------------------------------------------------------- lifecycle

test('backgrounding flushes via sendBeacon, which survives a killed WebView', () => {
  setup()
  trail.log('ui.press', { target: 'x' })

  setVisibility('hidden')
  dispatch('global', 'visibilitychange')

  assert.equal(beacons().length, 1, 'nothing was beaconed')
  assert.equal(beacons()[0].url, ENDPOINT)
})

test('pagehide beacons too', () => {
  setup()
  trail.log('ui.press', { target: 'x' })
  dispatch('global', 'pagehide')
  assert.equal(beacons().length, 1)
})

test('window errors and rejections become ui.error', async () => {
  const calls = setup()
  dispatch('global', 'error', { message: 'kaboom', filename: 'app.js', lineno: 12 })
  dispatch('global', 'unhandledrejection', { reason: new Error('nope') })

  const { events } = await drain(calls)
  const errors = events.filter((e) => e.type === 'ui.error')
  assert.equal(errors.length, 2)
  assert.equal(errors[0].label, 'kaboom')
  assert.equal(errors[1].label, 'nope')
})

test('going online flushes what piled up offline', async () => {
  const calls = setup()
  trail.log('ui.press', { target: 'waiting' })
  dispatch('global', 'online')
  await settle() // the online handler's flush is a couple of microtasks deep

  const { events } = await drain(calls)
  assert.ok(
    events.some((e) => e.target === 'waiting'),
    'what was queued offline never went out',
  )
  assert.ok(
    events.some((e) => e.type === 'app.lifecycle' && e.target === 'online'),
    'coming back online was not itself recorded',
  )
})

// ------------------------------------------------------------------ debug

test('debug mirrors to the console and can be turned off again', () => {
  setup()
  const original = console.log
  const lines = []
  console.log = (...args) => lines.push(args.join(' '))

  try {
    trail.debug(true)
    assert.equal(trail.debugging(), true)
    trail.log('ui.press', { target: 'btn', label: 'Sign in' })
    assert.ok(lines.length > 0, 'debug(true) printed nothing')
    assert.ok(lines.join(' ').includes('Sign in'))

    trail.debug(false)
    const after = lines.length
    trail.log('ui.press', { target: 'btn2' })
    assert.equal(lines.length, after, 'debug(false) still printed')
  } finally {
    console.log = original
  }
})

// The point of the live mirror is typing this into DevTools mid-session.
test('__trail is exposed globally for the console', () => {
  setup()
  assert.equal(typeof globalThis.__trail?.debug, 'function')
  assert.equal(typeof globalThis.__trail?.log, 'function')
})
