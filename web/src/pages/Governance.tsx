import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import { summarize, type Call } from '../calls'
import { S } from '../strings'

export function Governance() {
  const [calls, setCalls] = useState<Call[]>([])
  const since = useRef(0)

  useEffect(() => {
    const load = () =>
      api
        .calls(since.current)
        .then((r) => {
          since.current = r.next
          if (r.calls.length) setCalls((prev) => [...r.calls.reverse(), ...prev].slice(0, 500))
        })
        .catch(() => {})
    load()
    const t = setInterval(load, 2000)
    return () => clearInterval(t)
  }, [])

  const sum = summarize(calls)
  return (
    <div className="page">
      <div className="tiles">
        <div className="tile">
          <div className="tile-value">{sum.total}</div>
          <div className="tile-label">{S.calls}</div>
        </div>
        <div className="tile">
          <div className="tile-value">{sum.routed}</div>
          <div className="tile-label">{S.routing}</div>
        </div>
        <div className="tile">
          <div className="tile-value">{sum.blocked}</div>
          <div className="tile-label">{S.blocked}</div>
        </div>
      </div>
      <p className="note">{S.governanceNote}</p>
      <section className="card">
        <table className="table">
          <thead>
            <tr>
              <th>{S.colTime}</th>
              <th>{S.colSession}</th>
              <th>{S.colKind}</th>
              <th>{S.colModel}</th>
              <th>{S.colStatus}</th>
              <th>{S.latency}</th>
            </tr>
          </thead>
          <tbody>
            {calls.length === 0 && (
              <tr>
                <td colSpan={6} className="muted">
                  {S.noCalls}
                </td>
              </tr>
            )}
            {calls.map((c) => (
              <tr key={c.seq} className={c.blocked ? 'row-blocked' : ''}>
                <td className="mono">{new Date(c.time).toLocaleTimeString('ja-JP')}</td>
                <td className="mono">{c.actor || '—'}</td>
                <td>{c.kind === 'claude' ? 'Claude' : c.kind === 'gemini' ? 'Gemini' : '—'}</td>
                <td className="mono">
                  {c.routed ? (
                    <>
                      {c.requested} → {c.model} <span className="tag">{S.routing}</span>
                    </>
                  ) : (
                    c.model || c.requested
                  )}
                </td>
                <td className={c.status >= 400 ? 'status-bad' : 'status-ok'}>{c.status}</td>
                <td className="mono">{c.latencyMs} ms</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </div>
  )
}
