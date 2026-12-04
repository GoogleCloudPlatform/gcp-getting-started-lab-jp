import { describe, expect, it } from 'vitest'
import { idleSetting, resumeLabel, resumeTime, startTime, stateLabel } from './strings'

describe('formatting', () => {
  it('formats the last resume time', () => {
    expect(resumeLabel(353)).toBe('前回の再開: 353 ms')
  })
  it('formats a fresh resume time', () => {
    expect(resumeTime(230)).toBe('再開時間: 230 ms')
  })
  it('formats how long a new session took to start', () => {
    expect(startTime(140)).toBe('起動時間: 140 ms')
  })
  it('formats the auto-suspend setting', () => {
    expect(idleSetting(30)).toBe('自動一時停止: 30 秒')
  })
  it('maps session states to the console wording', () => {
    expect(stateLabel('running')).toBe('実行中')
    expect(stateLabel('suspended')).toBe('一時停止中（0 vCPU）')
    expect(stateLabel('resuming')).toBe('再開中')
    expect(stateLabel('suspending')).toBe('一時停止しています')
    expect(stateLabel('crashed')).toBe('エラー')
    expect(stateLabel('something-new')).toBe('不明')
  })
})
