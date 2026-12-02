import { expect, test } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import type { CapacityView } from '../types'
import { ResourcesPanel } from './ResourcesPanel'

const ceiling = { cpu: '2', memory: '4Gi', cpu_limit: '4', memory_limit: '8Gi', storage: '40Gi', pods: '20' }
const base: CapacityView = { requested: { ...ceiling, cpu: '1500m', memory: '3Gi' }, ceiling, fits: true, above_default: false, over_ceiling: false }
const gi = 1024 ** 3
const cluster = {
  allocatable: { cpu_milli: 8000, memory_bytes: 16 * gi }, labs: { cpu_milli: 2000, memory_bytes: 4 * gi }, crucible: { cpu_milli: 500, memory_bytes: gi },
  system: { cpu_milli: 500, memory_bytes: gi }, free: { cpu_milli: 5000, memory_bytes: 10 * gi }, hosted_running: 2, hosted_max: 6,
}

test('storage reads as a size', () => {
  expect(renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, requested: { ...base.requested, storage: '10Gi' } }} />)).toContain('10 GiB')
})

test('asks for beside the most per lab, no cluster breakdown unless sent', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={base} />)
  expect(h).toContain('Asks for')
  expect(h).toContain('Most per lab')
  expect(h).toContain('1.5 CPU')
  expect(h).toContain('3 GiB')
  expect(h).not.toContain('<meter')
  expect(h).not.toContain('Over the limit')
  expect(h).not.toContain('fit right now')
})

test('cluster room: four meters with text, and the hosted count', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, cluster }} />)
  for (const l of ['Reserved by labs', 'Reserved by Crucible', 'Reserved by the system', 'Free']) expect(h).toContain(l)
  expect((h.match(/<meter/g) ?? []).length).toBe(8)
  expect(h).toContain('2 CPU of 8 CPU')
  expect(h).toContain('2 of 6 hosted labs running')
})

test('over the limit and not fitting are said in words', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, requested: { ...base.requested, cpu: '3' }, over_ceiling: true, fits: false }} />)
  expect(h).toContain('Over the limit')
  expect(h).toContain('fit right now')
})

test('the lobby speaks from the trainee side', () => {
  const h = renderToStaticMarkup(<ResourcesPanel lobby capacity={{ ...base, above_default: true }} />)
  expect(h).toContain("On Crucible&#x27;s cluster this lab waits for an approver.")
})
