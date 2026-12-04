// Pure helpers for the 「フロア」 view.

export interface FloorTile { id: string; harness: string; state: string; screen: string }
export interface FloorView { running: number; suspended: number; workers: number; tiles: FloorTile[] }
export interface TaskSession { id: string; title: string; state: string }
export interface TaskRun { running: boolean; sessions: TaskSession[] }

// tileLines returns the last n non-empty lines of a terminal screen, trailing spaces removed.
export function tileLines(screen: string, n: number): string[] {
  return screen
    .split('\n')
    .map((l) => l.trimEnd())
    .filter((l) => l !== '')
    .slice(-n)
}

// floorHeadline is the counts line above the grid; a running session occupies one worker.
export function floorHeadline(v: { running: number; suspended: number; workers: number }): string {
  return `実行中 ${v.running} ・ 一時停止中 ${v.suspended} ・ 使用中のワーカー ${Math.min(v.running, v.workers)}/${v.workers}`
}

// taskSummary describes the latest 「まとめて依頼」 run, or nothing before the first run.
export function taskSummary(run: TaskRun): string {
  if (run.sessions.length === 0) return ''
  const count = (s: string) => run.sessions.filter((x) => x.state === s).length
  return `依頼 ${run.sessions.length} 件（入力済み ${count('typed')} ・ 準備中 ${count('waiting')} ・ 失敗 ${count('failed')}）`
}
