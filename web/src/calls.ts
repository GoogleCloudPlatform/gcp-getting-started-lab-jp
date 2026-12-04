export interface Call {
  seq: number
  time: string
  actor: string
  kind: string
  requested: string
  model: string
  routed: boolean
  blocked: boolean
  status: number
  latencyMs: number
}

export function summarize(calls: Call[]) {
  return {
    total: calls.length,
    routed: calls.filter((c) => c.routed).length,
    blocked: calls.filter((c) => c.blocked).length,
  }
}
