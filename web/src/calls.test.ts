import { describe, expect, it } from 'vitest'
import { summarize, type Call } from './calls'

const call = (over: Partial<Call>): Call => ({
  seq: 1, time: '2026-12-04T00:00:00Z', actor: 's-cc-aaaaaa', kind: 'claude', requested: 'claude-sonnet-5-5',
  model: 'claude-sonnet-5-5', routed: false, blocked: false, status: 200, latencyMs: 1200, ...over,
})

describe('governance counters', () => {
  it('counts calls, routed calls and blocked calls', () => {
    const s = summarize([call({}), call({ routed: true }), call({ blocked: true, status: 401 }), call({ blocked: true, status: 404 })])
    expect(s).toEqual({ total: 4, routed: 1, blocked: 2 })
  })
  it('handles an empty log', () => {
    expect(summarize([])).toEqual({ total: 0, routed: 0, blocked: 0 })
  })
})
