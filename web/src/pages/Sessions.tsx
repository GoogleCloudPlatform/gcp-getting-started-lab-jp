import { useCallback, useEffect, useState } from 'react'
import { api, harnessLabel, shortPod, subscribe, type ConsoleConfig, type Session } from '../api'
import { StatePill } from '../components/StatePill'
import { TerminalPanel } from '../components/Terminal'
import { idleSetting, resumeLabel, S } from '../strings'

export function Sessions({ initialSelected = null }: { initialSelected?: string | null }) {
  const [cfg, setCfg] = useState<ConsoleConfig | null>(null)
  const [harness, setHarness] = useState('claude-code')
  const [sessions, setSessions] = useState<Session[]>([])
  const [selected, setSelected] = useState<string | null>(initialSelected)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const refresh = useCallback(() => api.sessions().then(setSessions).catch((e) => setError(String(e))), [])
  useEffect(() => {
    api.config().then((c) => {
      setCfg(c)
      if (c.harnesses.length && !c.harnesses.some((h) => h.id === harness)) setHarness(c.harnesses[0].id)
    })
    refresh()
    const stop = subscribe(() => refresh())
    const t = setInterval(refresh, 5000)
    return () => {
      stop()
      clearInterval(t)
    }
  }, [refresh])

  const create = async () => {
    setBusy(true)
    setError(null)
    try {
      const { id } = await api.create(harness)
      await refresh()
      setSelected(id)
    } catch (e) {
      setError(String(e))
    } finally {
      setBusy(false)
    }
  }

  const current = sessions.find((s) => s.id === selected)
  return (
    <div className="sessions">
      <aside className="side">
        <section className="card">
          <h2>{S.create}</h2>
          <label className="field-label">{S.harness}</label>
          {cfg?.harnesses.map((h) => (
            <label key={h.id} className={`radio ${harness === h.id ? 'radio-on' : ''}`}>
              <input type="radio" name="harness" checked={harness === h.id} onChange={() => setHarness(h.id)} />
              <span className="radio-title">{h.label}</span>
              <span className="radio-sub">{h.model}</span>
            </label>
          ))}
          <label className="field-label">{S.repo}</label>
          <select className="select" disabled value="todo-api">
            <option value="todo-api">todo-api</option>
          </select>
          <button className="primary" onClick={create} disabled={busy || !cfg?.harnesses.length}>
            {busy ? S.creating : S.createButton}
          </button>
          {error && <p className="error">{error}</p>}
        </section>
        <section className="card list">
          <h2>{S.sessionsTitle}</h2>
          {sessions.length === 0 && <p className="muted">{S.noSessions}</p>}
          {sessions.map((s) => (
            <button key={s.id} className={`session ${s.id === selected ? 'session-on' : ''}`} onClick={() => setSelected(s.id)}>
              <span className="session-id">{s.id}</span>
              <span className="session-harness">{harnessLabel(s.harness)}</span>
              <StatePill state={s.state} />
              <span className="session-meta">
                {s.worker ? `${S.worker} …${shortPod(s.worker)}` : ''}
                {s.lastResumeMs !== null ? ` ${resumeLabel(s.lastResumeMs)}` : ''}
              </span>
            </button>
          ))}
        </section>
      </aside>
      <main className="main">
        {current ? (
          <>
            <div className="toolbar">
              <span className="toolbar-id">{current.id}</span>
              <span className="toolbar-harness">{harnessLabel(current.harness)}</span>
              <StatePill state={current.state} />
              <span className="spacer" />
              <label className="idle">
                <select
                  className="select"
                  value={cfg?.idleSeconds ?? 30}
                  onChange={(e) => {
                    const v = Number(e.target.value)
                    api.settings(v).then(() => cfg && setCfg({ ...cfg, idleSeconds: v }))
                  }}
                >
                  {[15, 30, 60, 120].map((n) => (
                    <option key={n} value={n}>
                      {idleSetting(n)}
                    </option>
                  ))}
                </select>
              </label>
              <button className="secondary" disabled={current.state !== 'running'} onClick={() => api.suspend(current.id).then(refresh)}>
                {S.suspend}
              </button>
              <button
                className="text"
                onClick={() =>
                  api.remove(current.id).then(() => {
                    setSelected(null)
                    refresh()
                  })
                }
              >
                {S.delete}
              </button>
            </div>
            <TerminalPanel key={current.id} sessionId={current.id} />
          </>
        ) : (
          <div className="empty">{S.pickSession}</div>
        )}
      </main>
    </div>
  )
}
