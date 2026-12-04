import { useEffect, useState } from 'react'
import { api, harnessLabel, shortPod, subscribe, type ConsoleConfig, type Session, type WorkersView } from '../api'
import { S } from '../strings'

export function Workers() {
  const [view, setView] = useState<WorkersView | null>(null)
  const [sessions, setSessions] = useState<Session[]>([])
  const [cfg, setCfg] = useState<ConsoleConfig | null>(null)
  const [harness, setHarness] = useState('claude-code')
  const [count, setCount] = useState(20)
  const [notice, setNotice] = useState<string | null>(null)

  useEffect(() => {
    const load = () => {
      api.workers().then(setView).catch(() => {})
      api.sessions().then(setSessions).catch(() => {})
    }
    api.config().then(setCfg)
    load()
    const stop = subscribe(load)
    const t = setInterval(load, 2000)
    return () => {
      stop()
      clearInterval(t)
    }
  }, [])

  const suspended = sessions.filter((s) => s.state === 'suspended')
  const tiles = view
    ? [
        { label: S.sessionsCount, value: view.counts.sessions },
        { label: S.running, value: view.counts.running },
        { label: S.suspendedCount, value: view.counts.suspended },
        { label: S.idleWorkers, value: view.counts.idleWorkers },
        { label: S.podPerAgent, value: view.podPerAgent, hint: S.podPerAgentHint },
      ]
    : []
  return (
    <div className="page">
      <div className="tiles">
        {tiles.map((t) => (
          <div key={t.label} className="tile" title={t.hint}>
            <div className="tile-value">{t.value}</div>
            <div className="tile-label">
              {t.label}
              {t.hint && <span className="hint">（{t.hint}）</span>}
            </div>
          </div>
        ))}
      </div>
      <section className="card">
        <h2>
          {S.workersTitle}（{view?.workers.length ?? 0}）
        </h2>
        <div className="workers">
          {view?.workers.map((w) => (
            <div key={w.pod} className={`worker ${w.session ? 'worker-busy' : ''}`}>
              <div className="worker-pod">…{shortPod(w.pod)}</div>
              <div className="worker-session">{w.session || S.workerIdle}</div>
            </div>
          ))}
        </div>
      </section>
      <section className="card">
        <h2>
          {S.snapshotsTitle}（{suspended.length}）
        </h2>
        <div className="chips">
          {suspended.map((s) => (
            <span key={s.id} className="chip" title={harnessLabel(s.harness)}>
              {s.id}
            </span>
          ))}
        </div>
      </section>
      <section className="card bulk">
        <h2>{S.bulkTitle}</h2>
        <select className="select" value={harness} onChange={(e) => setHarness(e.target.value)}>
          {cfg?.harnesses.map((h) => (
            <option key={h.id} value={h.id}>
              {h.label}
            </option>
          ))}
        </select>
        <select className="select" value={count} onChange={(e) => setCount(Number(e.target.value))}>
          {[10, 20, 50, 100].map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
        <button className="secondary" onClick={() => api.bulk(harness, count).then(() => setNotice(S.bulkStarted(count)))}>
          {S.bulkButton}
        </button>
        {notice && <p className="muted">{notice}</p>}
      </section>
    </div>
  )
}
