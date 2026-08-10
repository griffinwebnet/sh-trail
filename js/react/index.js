// React adapter. Optional, the core is plain DOM and works in any framework.
//
// Everything here is about the things React hides from a document-level
// listener: client-side navigation (no page load fires), and render errors
// (which unmount the tree instead of throwing to window.onerror).

import { Component, useEffect, useRef } from 'react'
import { flush, log } from '../index.js'

/**
 * Records every navigation as a ui.nav event.
 *
 * Screen changes are the skeleton the rest of the trail hangs on: a press is
 * only interpretable if you know which screen it happened on. The screen the
 * user came *from* matters too, "landed on Login" reads very differently when
 * the previous screen was Dashboard.
 *
 * Pass the current location from whichever router you use:
 *
 *   useRouteLogging(useLocation())
 */
export function useRouteLogging(location) {
  const previous = useRef(null)

  useEffect(() => {
    const path = location?.pathname ?? globalThis.location?.pathname ?? ''
    const to = path + (location?.search ?? '')
    log('ui.nav', { screen: path, target: to, from: previous.current ?? '' })
    previous.current = to
  }, [location])
}

/**
 * @typedef {object} TrailBoundaryProps
 * @property {import('react').ReactNode} [children]
 * @property {string} [boundary] names this boundary in the recorded event
 * @property {import('react').ReactNode |
 *           ((message: string) => import('react').ReactNode)} [fallback]
 *           rendered after a crash; a function receives the error message
 *
 * @typedef {object} TrailBoundaryState
 * @property {boolean} failed
 * @property {string} message
 */

/**
 * Catches render errors, records them, and shows a recoverable screen.
 *
 * Without this a thrown error unmounts the whole React tree and the user sees
 * a blank page, the worst possible bug report, because it carries no
 * information at all. Here the crash becomes a ui.error with the component
 * stack, flushed immediately rather than waiting for a batch timer a crashing
 * app may never reach.
 *
 * @extends {Component<TrailBoundaryProps, TrailBoundaryState>}
 */
export class TrailBoundary extends Component {
  constructor(props) {
    super(props)
    this.state = { failed: false, message: '' }
  }

  static getDerivedStateFromError(error) {
    return { failed: true, message: error?.message ?? 'Unexpected error' }
  }

  componentDidCatch(error, info) {
    log('ui.error', {
      target: this.props.boundary ?? 'root',
      label: error?.name ?? 'Error',
      outcome: 'RENDER_FAILED',
      message: error?.message ?? '',
      // First few frames only: the whole stack is long, and its top is what
      // identifies the component that failed.
      stack: (info?.componentStack ?? '').trim().split('\n').slice(0, 5).join(' | '),
    })
    flush()
  }

  render() {
    if (!this.state.failed) return this.props.children
    if (typeof this.props.fallback === 'function') {
      return this.props.fallback(this.state.message)
    }
    return this.props.fallback ?? null
  }
}
