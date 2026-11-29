import type { ItemView, Outline } from '../types'

export type Step = { module: string; moduleTitle: string; item: ItemView; path: string }

export function itemPath(base: string, module: string, it: ItemView) {
  return it.kind === 'reading' ? `${base}/${module}/read/${it.id}` : `${base}/${module}/${it.kind}`
}

// The first item, in outline order, in an open module that is new or in progress. With `after`, only later items count.
export function nextStep(o: Outline, base: string, after?: { module: string; kind: ItemView['kind']; id?: string }): Step | undefined {
  let past = !after
  for (const m of o.modules) {
    for (const it of m.items) {
      if (!past) {
        past = m.id === after!.module && it.kind === after!.kind && (it.kind !== 'reading' || it.id === after!.id)
        continue
      }
      if (!m.locked && (it.status === 'new' || it.status === 'in_progress')) return { module: m.id, moduleTitle: m.title, item: it, path: itemPath(base, m.id, it) }
    }
  }
}

export function stepLabel(s: Step) {
  return s.item.kind === 'reading' ? s.item.title : `${s.item.kind === 'quiz' ? 'Quiz' : 'Lab'}: ${s.moduleTitle}`
}
