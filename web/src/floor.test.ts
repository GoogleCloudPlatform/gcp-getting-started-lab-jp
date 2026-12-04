import { describe, expect, it } from 'vitest'
import { floorHeadline, taskSummary, tileLines } from './floor'

describe('floor helpers', () => {
  it('keeps the last non-empty lines of a screen for a tile', () => {
    const screen = 'a\n\nb   \nc\n\n\n'
    expect(tileLines(screen, 2)).toEqual(['b', 'c'])
    expect(tileLines('', 3)).toEqual([])
  })
  it('summarises the floor with busy workers capped at the pool size', () => {
    expect(floorHeadline({ running: 10, suspended: 90, workers: 10 })).toBe('実行中 10 ・ 一時停止中 90 ・ 使用中のワーカー 10/10')
    expect(floorHeadline({ running: 3, suspended: 0, workers: 10 })).toBe('実行中 3 ・ 一時停止中 0 ・ 使用中のワーカー 3/10')
  })
  it('summarises a task run', () => {
    const run = { running: true, sessions: [{ id: 'a', title: 't', state: 'typed' }, { id: 'b', title: 't', state: 'waiting' }, { id: '', title: 't', state: 'failed' }] }
    expect(taskSummary(run)).toBe('依頼 3 件（入力済み 1 ・ 準備中 1 ・ 失敗 1）')
    expect(taskSummary({ running: false, sessions: [] })).toBe('')
  })
})
