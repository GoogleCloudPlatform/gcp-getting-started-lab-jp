import type { Call } from './calls'
import type { FloorView, TaskRun } from './floor'

export interface HarnessInfo { id: string; label: string; model: string }
export interface ConsoleConfig { harnesses: HarnessInfo[]; idleSeconds: number }
export interface Session { id: string; harness: string; state: string; worker: string; lastResumeMs: number | null; createdAt: string }
export interface WorkersView {
  workers: { pod: string; state: string; session: string }[]
  counts: { sessions: number; running: number; suspended: number; idleWorkers: number }
  podPerAgent: number
}

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path)
  if (!r.ok) throw new Error(`${path}: ${r.status}`)
  return r.json() as Promise<T>
}

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) })
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status}`)
  return r
}

export const api = {
  config: () => get<ConsoleConfig>('/api/config'),
  sessions: () => get<Session[]>('/api/sessions'),
  create: async (harness: string) => (await send('POST', '/api/sessions', { harness })).json() as Promise<{ id: string }>,
  suspend: (id: string) => send('POST', `/api/sessions/${id}/suspend`),
  remove: (id: string) => send('DELETE', `/api/sessions/${id}`),
  workers: () => get<WorkersView>('/api/workers'),
  calls: (since: number) => get<{ calls: Call[]; next: number }>(`/api/calls?since=${since}`),
  settings: (idleSeconds: number) => send('PUT', '/api/settings', { idleSeconds }),
  bulk: (harness: string, count: number) => send('POST', '/api/bulk', { harness, count }),
  floor: () => get<FloorView>('/api/floor'),
  tasks: () => get<TaskRun>('/api/floor/tasks'),
  runTasks: () => send('POST', '/api/floor/tasks'),
}

// subscribe calls onEvent for every server-sent event (session state changes, resumes).
export function subscribe(onEvent: (e: { type: string; id?: string; state?: string; resumeMs?: number }) => void): () => void {
  const es = new EventSource('/api/events')
  es.onmessage = (m) => onEvent(JSON.parse(m.data))
  return () => es.close()
}

export const harnessLabel = (id: string) => (id === 'claude-code' ? 'Claude Code' : id === 'antigravity' ? 'Antigravity CLI' : id)
export const shortPod = (pod: string) => (pod ? pod.slice(-5) : '—')
