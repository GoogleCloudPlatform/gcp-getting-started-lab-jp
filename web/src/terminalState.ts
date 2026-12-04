// How the terminal panel reacts to the factory's control messages on the WebSocket.
import { S } from './strings'

export type Overlay = 'none' | 'suspended' | 'waiting'

export interface TerminalState {
  overlay: Overlay
  screenToPaint: string | null // last screen of a suspended session, painted dimmed until it resumes
  startMs: number | null // how long a new session took to start (first open)
  lastResumeMs: number | null
  error: string | null
}

export type Control =
  | { type: 'state'; state: string; screen?: string }
  | { type: 'waiting' }
  | { type: 'started'; ms: number }
  | { type: 'resumed'; ms: number }
  | { type: 'error'; message: string }
  | { type: 'closed' } // the browser's WebSocket to the console closed (port-forward or factory gone)

export const initialTerminalState: TerminalState = {
  overlay: 'none',
  screenToPaint: null,
  startMs: null,
  lastResumeMs: null,
  error: null,
}

export function reduce(s: TerminalState, m: Control): TerminalState {
  switch (m.type) {
    case 'state':
      if (m.state === 'suspended') {
        return { ...s, overlay: 'suspended', screenToPaint: m.screen ?? '', startMs: null, lastResumeMs: null }
      }
      return m.state === 'running' ? { ...s, overlay: 'none', screenToPaint: null } : s
    case 'waiting':
      return { ...s, overlay: 'waiting' }
    case 'started':
      return { ...s, overlay: 'none', screenToPaint: null, startMs: m.ms, lastResumeMs: null, error: null }
    case 'resumed':
      return { ...s, overlay: 'none', screenToPaint: null, startMs: null, lastResumeMs: m.ms, error: null }
    case 'error': // a failed wait for a worker leaves the session suspended
      return { ...s, error: m.message, overlay: s.overlay === 'waiting' ? 'suspended' : s.overlay }
    case 'closed':
      return { ...s, error: S.connectionLost, overlay: 'none' }
    default:
      return s
  }
}
