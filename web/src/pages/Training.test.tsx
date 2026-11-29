import { describe, expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter, Route, Routes } from 'react-router'
import { TrainingPage } from './Training'
import type { Outline } from '../types'

let data: Outline
let swords: unknown[] = []
vi.mock('../useFetch', () => ({ useFetch: (url: string) => ({ data: url.includes('forge') ? { swords } : data, error: undefined }) }))

const outline = (over: Partial<Outline>): Outline => ({
  team: 't', training: 'x', title: 'X', description: '', progression: 'linear', percent: 0,
  modules: [
    { id: 'a', title: 'A', locked: false, complete: false, items: [{ kind: 'reading', id: 'r1', title: 'Intro', status: 'new' }, { kind: 'quiz', id: 'q', title: 'Quiz', status: 'pending_review' }] },
    { id: 'b', title: 'B', locked: true, complete: false, items: [{ kind: 'lab', id: 'l', title: 'Lab', status: 'complete' }] },
  ],
  ...over,
})
const html = () => renderToStaticMarkup(<MemoryRouter initialEntries={['/p/t/x']}><Routes><Route path="/p/:team/:training" element={<TrainingPage />} /></Routes></MemoryRouter>)

describe('Training page', () => {
  test('starts, then continues, with plain statuses and a locked reason', () => {
    data = outline({})
    const h = html()
    expect(h).toContain('Start: Intro')
    expect(h).toContain('href="/p/t/x/m/a/read/r1"')
    expect(h).toContain('Not started')
    expect(h).toContain('Waiting for a scorer')
    expect(h).toContain('Done')
    expect(h).toContain('Finish the modules above to open this one.')
    data = outline({ percent: 10 })
    expect(html()).toContain('Continue: Intro')
  })
  test('free progression gives no locked reason', () => {
    data = outline({ progression: 'free' })
    expect(html()).not.toContain('Finish the modules above')
  })
  test('waiting for a scorer, and finished', () => {
    data = outline({ modules: [{ id: 'a', title: 'A', locked: false, complete: false, items: [{ kind: 'quiz', id: 'q', title: 'Quiz', status: 'pending_review' }] }] })
    expect(html()).toContain('The rest is waiting for a scorer.')
    data = outline({ modules: [{ id: 'a', title: 'A', locked: false, complete: false, items: [{ kind: 'quiz', id: 'q', title: 'Quiz', status: 'complete' }] }] })
    const h = html()
    expect(h).toContain('Raise your score in an open module to go on.')
    expect(h).not.toContain('waiting for a scorer')
    data = outline({ modules: [{ id: 'a', title: 'A', locked: false, complete: true, items: [{ kind: 'quiz', id: 'q', title: 'Quiz', status: 'complete' }] }] })
    expect(html()).toContain('finished this training')
  })
  test('the main link is primary; the sword rides in the bar caption', () => {
    data = outline({ percent: 10 })
    swords = []
    let h = html()
    expect(h).toContain('class="button-link primary"')
    expect(h).toContain('10% forged')
    expect(h).not.toContain('your sword')
    swords = [{ training: 'x', rank: 'Iron', percent: 10, next: { name: 'Steel', at: 40 } }]
    h = html()
    expect(h).toContain('10% forged · your sword: Iron, next Steel at 40%')
    expect(h).not.toContain('sword-line')
    swords = [{ training: 'x', rank: 'Iron', percent: 10 }]
    expect(html()).toContain('your sword: Iron, finished')
  })
})
