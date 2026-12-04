import { describe, expect, it } from 'vitest'
import { initialTerminalState, reduce } from './terminalState'
import { S } from './strings'

describe('terminal control protocol', () => {
  it('shows the cached screen and the suspended overlay', () => {
    const s = reduce(initialTerminalState, { type: 'state', state: 'suspended', screen: '❯ old' })
    expect(s.overlay).toBe('suspended')
    expect(s.screenToPaint).toBe('❯ old')
  })
  it('switches to waiting while the router parks the request', () => {
    const s = reduce({ ...initialTerminalState, overlay: 'suspended' }, { type: 'waiting' })
    expect(s.overlay).toBe('waiting')
  })
  it('clears the overlay and shows the resume time on resume', () => {
    const s = reduce({ ...initialTerminalState, overlay: 'waiting' }, { type: 'resumed', ms: 230 })
    expect(s.overlay).toBe('none')
    expect(s.lastResumeMs).toBe(230)
    expect(s.screenToPaint).toBeNull()
  })
  it('shows how long a new session took to start, not a resume time', () => {
    const s = reduce(initialTerminalState, { type: 'started', ms: 140 })
    expect(s.overlay).toBe('none')
    expect(s.startMs).toBe(140)
    expect(s.lastResumeMs).toBeNull()
  })
  it('hides the previous start or resume time while suspended', () => {
    const s = reduce({ ...initialTerminalState, lastResumeMs: 20, startMs: 140 }, { type: 'state', state: 'suspended', screen: '' })
    expect(s.lastResumeMs).toBeNull()
    expect(s.startMs).toBeNull()
  })
  it('keeps an error visible until the next resume', () => {
    let s = reduce(initialTerminalState, { type: 'error', message: 'ワーカーの空きがありません' })
    expect(s.error).toBe('ワーカーの空きがありません')
    s = reduce(s, { type: 'resumed', ms: 300 })
    expect(s.error).toBeNull()
  })
  it('clears the overlay when another tab has resumed the session', () => {
    const s = reduce({ ...initialTerminalState, overlay: 'suspended', screenToPaint: '❯ old' }, { type: 'state', state: 'running' })
    expect(s.overlay).toBe('none')
    expect(s.screenToPaint).toBeNull()
  })
  it('goes back to the suspended overlay when the wait for a worker fails', () => {
    const s = reduce({ ...initialTerminalState, overlay: 'waiting' }, { type: 'error', message: 'ワーカーの空きがありません' })
    expect(s.overlay).toBe('suspended')
    expect(s.error).toBe('ワーカーの空きがありません')
  })
  it('says so when the connection to the console drops', () => {
    const s = reduce({ ...initialTerminalState, overlay: 'waiting' }, { type: 'closed' })
    expect(s.error).toBe(S.connectionLost)
    expect(s.overlay).toBe('none')
  })
  it('ignores unknown messages', () => {
    expect(reduce(initialTerminalState, { type: 'mystery' } as never)).toEqual(initialTerminalState)
  })
})
