import { useCallback, useEffect, useState } from 'react'
import { api, harnessLabel } from '../api'
import { floorHeadline, taskSummary, tileLines, type FloorView, type TaskRun } from '../floor'
import { S } from '../strings'

// Floor shows every running session as a live, read-only mini-terminal, plus recently suspended ones dimmed.
// It only reads what the factory already has: watching never wakes a session or keeps it awake.
export function Floor({ onOpen }: { onOpen: (id: string) => void }) {
  const [view, setView] = useState<FloorView | null>(null)
  const [run, setRun] = useState<TaskRun>({ running: false, sessions: [] })
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(() => {
    api.floor().then(setView).catch((e) => setError(String(e)))
    api.tasks().then(setRun).catch(() => {})
  }, [])
  useEffect(() => {
    load()
    const t = setInterval(load, 1500)
    return () => clearInterval(t)
  }, [load])

  const start = async () => {
    setError(null)
    try {
      await api.runTasks()
      load()
    } catch (e) {
      setError(String(e))
    }
  }

  return (
    <div className="floor">
      <section className="card floor-head">
        <div>
          <h2>{S.floorTitle}</h2>
          <p className="floor-counts">{view ? floorHeadline(view) : '…'}</p>
          {taskSummary(run) && <p className="muted">{taskSummary(run)}</p>}
        </div>
        <button className="primary floor-run" disabled={run.running} onClick={start}>
          {run.running ? S.floorRunning : S.floorRun}
        </button>
      </section>
      {error && <p className="error">{error}</p>}
      {view && view.tiles.length === 0 && <p className="muted floor-empty">{S.floorEmpty}</p>}
      <div className="floor-grid">
        {view?.tiles.map((t) => (
          <button key={t.id} className={`floor-tile ${t.state === 'running' ? 'floor-tile-run' : 'floor-tile-sleep'}`} onClick={() => onOpen(t.id)}>
            <div className="floor-tile-top">
              <span className="floor-tile-id">{t.id}</span>
              <span className="floor-tile-harness">{harnessLabel(t.harness)}</span>
              <span className={`floor-tile-pill ${t.state === 'running' ? 'pill-run' : 'pill-sleep'}`}>
                {t.state === 'running' ? S.floorRunningPill : S.floorSuspended}
              </span>
            </div>
            <pre className="floor-tile-screen">{tileLines(t.screen, 12).join('\n')}</pre>
          </button>
        ))}
      </div>
    </div>
  )
}
