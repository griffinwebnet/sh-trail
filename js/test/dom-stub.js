// Ta Da! A DOM, in about 90 lines. Who needs a DOM library? Not me!
//
// No jsdom, no happy-dom, no vitest. Same arbitrary decision reasons as the
// rest of this package: it ships with zero dependencies, so its tests get to
// run with zero dependencies too. `node --test` and nothing else.
//
// This isn't a real DOM implementation. It's the six or seven things index.js
// actually touches, and no more. If you add a browser API to the module you'll
// have to add it here too, which is mildly annoying and also a decent hint
// that you should think about whether you actually need it.

/** The listeners the module registered, so tests can fire them by hand. */
export const listeners = { document: {}, global: {} }

function record(bag) {
  return (type, fn) => {
    ;(bag[type] = bag[type] || []).push(fn)
  }
}

/** Fire everything registered for an event type. */
export function dispatch(target, type, event = {}) {
  const bag = target === 'document' ? listeners.document : listeners.global
  for (const fn of bag[type] || []) fn(event)
}

/**
 * Build a fake element.
 *
 * closest() is the interesting one: the real thing walks up the tree matching
 * a selector, and the module leans on it to attribute a click on an <svg> to
 * the <button> around it. Rather than implement selector matching, an element
 * declares what it wants closest() to return. Tests set that explicitly, which
 * makes what's being exercised obvious at the call site.
 */
export function el({
  tag = 'button',
  id = '',
  text = '',
  attrs = {},
  disabled = false,
  closest,
} = {}) {
  const node = {
    tagName: tag.toUpperCase(),
    id,
    textContent: text,
    disabled,
    getAttribute: (name) => attrs[name] ?? null,
  }
  // Default: an element is its own nearest actionable ancestor. Pass
  // closest: null to model a click that landed on nothing interesting.
  node.closest = () => (closest === undefined ? node : closest)
  return node
}

/** A click event carrying the element the user actually hit. */
export const clickOn = (target) => ({ target })

export function installDOM({ pathname = '/', href = 'http://localhost/' } = {}) {
  listeners.document = {}
  listeners.global = {}

  globalThis.document = {
    addEventListener: record(listeners.document),
    visibilityState: 'visible',
  }
  globalThis.addEventListener = record(listeners.global)

  // defineProperty rather than assignment: Node ships its own read-only
  // `navigator` (and may yet ship `location`), and a plain `=` throws on a
  // getter-only global. This works whether or not the runtime already has one.
  define('location', { pathname, href })

  // sendBeacon records rather than sends, so the pagehide path is assertable.
  define('navigator', {
    beacons: [],
    sendBeacon(url, blob) {
      this.beacons.push({ url, blob })
      return true
    },
  })
}

function define(name, value) {
  Object.defineProperty(globalThis, name, { value, writable: true, configurable: true })
}

export function setPath(pathname) {
  globalThis.location.pathname = pathname
}

export function setVisibility(state) {
  globalThis.document.visibilityState = state
}

export const beacons = () => globalThis.navigator.beacons

/**
 * Replace fetch with a recorder.
 *
 * Returns the call log. `fail: true` makes every call reject, which is how the
 * offline/requeue path gets exercised without unplugging anything.
 */
export function stubFetch({ fail = false, status = 204 } = {}) {
  let failing = fail
  const calls = []

  globalThis.fetch = (url, options = {}) => {
    calls.push({ url, options, headers: options.headers })
    if (failing) return Promise.reject(new Error('offline'))
    return Promise.resolve({ status, ok: status < 400, json: () => Promise.resolve(null) })
  }

  // Flip the same stub rather than installing a new one. flush() sends through
  // the fetch it captured when it patched the global, so swapping globalThis
  // .fetch afterwards does nothing to it. Bringing the network "back" has to
  // happen on the original object.
  calls.setFail = (v) => {
    failing = v
  }
  return calls
}
