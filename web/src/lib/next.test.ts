import { describe, expect, test } from 'vitest'
import { nextStep, stepLabel } from './next'
import type { ItemView, Outline } from '../types'

const it = (kind: ItemView['kind'], id: string, status: ItemView['status']): ItemView => ({ kind, id, title: id, status })
const outline = (modules: Outline['modules']): Outline => ({ team: 't', training: 'x', title: 'X', description: '', progression: 'linear', percent: 0, modules })
const m = (id: string, items: ItemView[], locked = false) => ({ id, title: id.toUpperCase(), locked, complete: false, items })
const base = '/p/t/x/m'

describe('nextStep', () => {
  const o = outline([
    m('a', [it('reading', 'r1', 'complete'), it('quiz', 'q', 'pending_review'), it('reading', 'r2', 'in_progress')]),
    m('b', [it('reading', 'r3', 'new')], true),
    m('c', [it('lab', 'l', 'new')]),
  ])
  test('first unfinished item, skipping locked modules, complete and pending_review', () => {
    const s = nextStep(o, base)!
    expect(s.item.id).toBe('r2')
    expect(s.path).toBe('/p/t/x/m/a/read/r2')
  })
  test('after a reading, only later items count', () => {
    expect(nextStep(o, base, { module: 'a', kind: 'reading', id: 'r1' })!.item.id).toBe('r2')
    expect(nextStep(o, base, { module: 'a', kind: 'reading', id: 'r2' })!.item.kind).toBe('lab')
  })
  test('after a quiz, matched without id', () => {
    expect(nextStep(o, base, { module: 'a', kind: 'quiz' })!.item.id).toBe('r2')
  })
  test('nothing after the last item', () => {
    expect(nextStep(o, base, { module: 'c', kind: 'lab' })).toBeUndefined()
  })
  test('a finished outline has no step', () => {
    expect(nextStep(outline([m('a', [it('quiz', 'q', 'complete')])]), base)).toBeUndefined()
  })
  test('labels', () => {
    expect(stepLabel(nextStep(o, base)!)).toBe('r2')
    expect(stepLabel(nextStep(o, base, { module: 'a', kind: 'reading', id: 'r2' })!)).toBe('Lab: C')
  })
})
