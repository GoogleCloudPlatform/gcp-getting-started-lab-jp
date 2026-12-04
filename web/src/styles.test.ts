import { describe, expect, it } from 'vitest'
import css from './styles.css?raw'

// Breaks if one page's styles override another's. The summary cards on the ワーカー and ガバナンス tabs use `.tile`;
// a second `.tile` rule (the floor's dark terminal tiles once reused the name) turned those cards into black boxes.
describe('styles.css', () => {
  it('defines each selector once', () => {
    expect(css.length).toBeGreaterThan(1000)
    const selectors = [...css.matchAll(/^([^\s@}][^{]*?)\s*\{/gm)].map((m) => m[1].trim())
    const dupes = selectors.filter((s, i) => selectors.indexOf(s) !== i)
    expect(dupes).toEqual([])
  })
})
