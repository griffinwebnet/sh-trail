import { Component, type ReactNode } from 'react'

/** Minimal shape of a router location, matches react-router's useLocation(). */
export interface TrailLocation {
  pathname: string
  search?: string
}

/**
 * Records every navigation as a ui.nav event.
 *
 * Client-side routing fires no page load, so a document-level listener cannot
 * see it. Pass the location from your router:
 *
 *   useRouteLogging(useLocation())
 */
export function useRouteLogging(location?: TrailLocation): void

export interface TrailBoundaryProps {
  children?: ReactNode
  /** Names this boundary in the recorded event. Default 'root'. */
  boundary?: string
  /** Rendered after a crash. A function receives the error message. */
  fallback?: ReactNode | ((message: string) => ReactNode)
}

export interface TrailBoundaryState {
  failed: boolean
  message: string
}

/** Catches render errors, records them as ui.error, and flushes immediately. */
export class TrailBoundary extends Component<TrailBoundaryProps, TrailBoundaryState> {}