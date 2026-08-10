/**
 * sh-trail, browser half. Hand-written declarations so TypeScript consumers
 * get full types without the package needing a build step.
 */

export type EventType =
  | 'ui.press'
  | 'ui.nav'
  | 'ui.submit'
  | 'ui.error'
  | 'ui.permission'
  | 'ui.step'
  | 'api.call'
  | 'app.lifecycle'

export interface TrailOptions {
  /** Where batches are POSTed. Default '/api/v1/events'. */
  endpoint?: string
  /** Names the emitting app when several report to one trail. */
  app?: string
  /** Set false to disable capture entirely. Default true. */
  enabled?: boolean
  /** fetch credentials mode for the batch request. Default 'same-origin'. */
  credentials?: RequestCredentials
  /**
   * Wrap global fetch so every request is correlated and carries traceparent.
   * Default true, this is what makes coverage structural rather than a thing
   * each call site has to remember.
   */
  instrumentFetch?: boolean
  /** Attach the delegated click/submit listener. Default true. */
  captureInteractions?: boolean
  /** Optional bearer token for the batch request itself. */
  getToken?: (() => string | null | Promise<string | null>) | null
  /** Path prefixes whose requests are not logged. The endpoint is always excluded. */
  ignorePaths?: string[]
}

export interface EventFields {
  /** Route or screen. Defaults to location.pathname. */
  screen?: string
  /** Element id or data-trail value. */
  target?: string
  /** Human-readable name, worth far more in a trail than an id. */
  label?: string
  /** Stable outcome code, e.g. 'PERMISSION_DENIED_CAMERA'. */
  outcome?: string
  /** Override the correlating traceparent. Normally inferred. */
  traceparent?: string
  [key: string]: unknown
}

export interface TrailApi {
  init(options?: TrailOptions): TrailApi
  configure(options?: TrailOptions): void
  log(type: EventType, fields?: EventFields): void
  step(name: string, fields?: EventFields): void
  flush(opts?: { beacon?: boolean }): Promise<void>
  /** Mirror events to the console live. Settable from DevTools. */
  debug(on?: boolean): boolean
  debugging(): boolean
  clientSession(): string
  currentTraceparent(): string
  resetForTest(): void
}

export function init(options?: TrailOptions): TrailApi
export function configure(options?: TrailOptions): void
export function log(type: EventType, fields?: EventFields): void
export function step(name: string, fields?: EventFields): void
export function flush(opts?: { beacon?: boolean }): Promise<void>
export function debug(on?: boolean): boolean
export function debugging(): boolean
export function clientSession(): string
export function currentTraceparent(): string
export function resetForTest(): void

export const api: TrailApi
export const trail: TrailApi
export default api

declare global {
  interface Window {
    /** Exposed so the console mirror can be toggled from DevTools. */
    __trail?: TrailApi
  }
}