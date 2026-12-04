import { useState } from 'react'
import { Sessions } from './pages/Sessions'
import { Workers } from './pages/Workers'
import { Governance } from './pages/Governance'
import { Floor } from './pages/Floor'
import { S } from './strings'

type Tab = 'sessions' | 'floor' | 'workers' | 'governance'

export function App() {
  const [tab, setTab] = useState<Tab>('sessions')
  const [open, setOpen] = useState<string | null>(null)
  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <span className="logo" aria-hidden>
            ⬢
          </span>
          <span className="title">{S.appTitle}</span>
          <span className="subtitle">{S.appSubtitle}</span>
        </div>
        <nav className="tabs">
          {(['sessions', 'floor', 'workers', 'governance'] as Tab[]).map((t) => (
            <button key={t} className={`tab ${tab === t ? 'tab-on' : ''}`} onClick={() => setTab(t)}>
              {S.tabs[t]}
            </button>
          ))}
        </nav>
      </header>
      {tab === 'sessions' && <Sessions initialSelected={open} />}
      {tab === 'floor' && (
        <Floor
          onOpen={(id) => {
            setOpen(id)
            setTab('sessions')
          }}
        />
      )}
      {tab === 'workers' && <Workers />}
      {tab === 'governance' && <Governance />}
    </div>
  )
}
