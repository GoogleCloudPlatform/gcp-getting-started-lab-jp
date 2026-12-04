import { useEffect, useReducer, useRef } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { initialTerminalState, reduce, type Control } from '../terminalState'
import { resumeTime, startTime, S } from '../strings'

// TerminalPanel attaches xterm.js to a session's /tty through the factory. A new session starts as soon as it
// is opened and the factory reports the start time. When the session is suspended the last screen is painted
// dimmed with an overlay; the next keystroke resumes it and the factory reports the resume time.
export function TerminalPanel({ sessionId }: { sessionId: string }) {
  const host = useRef<HTMLDivElement>(null)
  const [st, dispatch] = useReducer(reduce, initialTerminalState)

  useEffect(() => {
    const term = new XTerm({
      fontFamily: '"Noto Sans Mono CJK JP", "Roboto Mono", Menlo, Consolas, monospace',
      fontSize: 14,
      cursorBlink: true,
      scrollback: 2000,
      theme: { background: '#1f1f1f', foreground: '#e8eaed', cursor: '#8ab4f8', selectionBackground: '#3c4043' },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(host.current!)
    fit.fit()
    term.focus()
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/sessions/${sessionId}/tty`)
    ws.binaryType = 'arraybuffer'
    const sendResize = () => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
    }
    ws.onopen = sendResize
    let unmounting = false
    ws.onclose = () => {
      if (!unmounting) dispatch({ type: 'closed' })
    }
    ws.onmessage = (ev) => {
      if (typeof ev.data === 'string') {
        const m = JSON.parse(ev.data) as Control
        dispatch(m)
        if (m.type === 'state' && m.state === 'suspended') {
          term.reset()
          term.write('\x1b[2m' + (m.screen ?? '').replace(/\n/g, '\r\n') + '\x1b[0m')
        }
        return
      }
      term.write(new Uint8Array(ev.data as ArrayBuffer))
    }
    const enc = new TextEncoder()
    const input = term.onData((d) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(enc.encode(d))
    })
    const onResize = () => {
      fit.fit()
      sendResize()
    }
    const ro = new ResizeObserver(onResize)
    ro.observe(host.current!)
    return () => {
      unmounting = true
      input.dispose()
      ro.disconnect()
      ws.close()
      term.dispose()
    }
  }, [sessionId])

  return (
    <div className="terminal-wrap">
      <div className="terminal-badges">
        {st.startMs !== null && <span className="badge badge-resume">{startTime(st.startMs)}</span>}
        {st.lastResumeMs !== null && <span className="badge badge-resume">{resumeTime(st.lastResumeMs)}</span>}
        {st.error && <span className="badge badge-error">{st.error}</span>}
      </div>
      <div className="terminal" ref={host} />
      {st.overlay !== 'none' && (
        <div className={`terminal-overlay overlay-${st.overlay}`}>{st.overlay === 'waiting' ? S.overlayWaiting : S.overlaySuspended}</div>
      )}
    </div>
  )
}
