import { expect, test } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import type { CapacityView } from '../types'
import { ResourcesPanel } from './ResourcesPanel'

const ceiling = { cpu: '2', memory: '4Gi', cpu_limit: '4', memory_limit: '8Gi', storage: '40Gi', pods: '20' }
const base: CapacityView = { isolation: 'vcluster', requested: { ...ceiling, cpu: '1500m', memory: '3Gi' }, ceiling, fits: true, above_default: false, over_ceiling: false }
const gi = 1024 ** 3
const cluster = {
  allocatable: { cpu_milli: 8000, memory_bytes: 16 * gi }, labs: { cpu_milli: 2000, memory_bytes: 4 * gi }, crucible: { cpu_milli: 500, memory_bytes: gi },
  system: { cpu_milli: 500, memory_bytes: gi }, free: { cpu_milli: 5000, memory_bytes: 10 * gi }, hosted_running: 2, hosted_max: 6, namespace_running: 1, namespace_max: 8,
}

test('storage reads as a size', () => {
  expect(renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, requested: { ...base.requested, storage: '10Gi' } }} />)).toContain('10 GiB')
})

test('each value sits on one row beside the most per lab, no cluster breakdown unless sent', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={base} />)
  expect(h).toContain('<th scope="col">Asks for</th><th scope="col">Most per lab</th>')
  expect(h).toContain('<th scope="row">CPU reserved</th><td>1.5 CPU</td><td>2 CPU</td>')
  expect(h).toContain('<th scope="row">Memory reserved</th><td>3 GiB</td><td>4 GiB</td>')
  expect(h).not.toContain('<meter')
  expect(h).not.toContain('Over the limit')
  expect(h).not.toContain('room')
})

test('cluster room: what the lab needs against what is free, then four rows of labelled meters with text, and the hosted count', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, cluster }} />)
  expect(h).toContain('It reserves 1.5 CPU and 3 GiB; 5 CPU and 10 GiB are free now.')
  for (const l of ['Reserved by labs', 'Reserved by Crucible', 'Reserved by the system', 'Free']) expect(h).toContain(l)
  expect((h.match(/<meter/g) ?? []).length).toBe(8)
  expect(h).toMatch(/CPU <meter[^>]*aria-label="Reserved by labs: CPU"[^>]*><\/meter> 2 of 8 CPU/)
  expect(h).toMatch(/Memory <meter[^>]*aria-label="Reserved by labs: memory"[^>]*><\/meter> 4 GiB of 16 GiB/)
  expect(h).toContain('2 of 6 hosted labs running')
})

test('over the limit is marked on the value; the lobby says who can fix it, once, and the approver that it can\'t start', () => {
  const over = { ...base, requested: { ...base.requested, cpu: '3' }, over_ceiling: true, fits: false, above_default: true }
  let h = renderToStaticMarkup(<ResourcesPanel lobby capacity={over} />)
  expect(h).toContain('<td>3 CPU<strong class="warn"> · Over the limit</strong></td>')
  expect(h.match(/role="status"/g)).toHaveLength(1) // one live region for every verdict line
  expect(h).toContain("Too big for Crucible&#x27;s cluster: it asks for more than one lab may have. Tell the training&#x27;s editors, or pick a cluster of your own.")
  expect(h).not.toContain('room for it') // the refusal says it all
  expect(h).not.toContain('approver')
  h = renderToStaticMarkup(<ResourcesPanel capacity={over} />)
  expect(h).toContain("It asks for more than one lab may have, so it can&#x27;t start on Crucible&#x27;s cluster even if approved.")
})

test('no room says what to do: the trainee tries later or elsewhere, the approver learns an approval now fails to start', () => {
  const full = { ...base, fits: false }
  expect(renderToStaticMarkup(<ResourcesPanel lobby capacity={full} />))
    .toContain("Crucible&#x27;s cluster has no room for it right now. Try again later, or pick a cluster of your own.")
  expect(renderToStaticMarkup(<ResourcesPanel capacity={{ ...full, above_default: true }} />))
    .toContain('No room right now: approved now, it fails to start; the trainee can start it again within an hour without asking.')
})

test('the lobby says plainly whether the lab starts at once or waits for an approver', () => {
  expect(renderToStaticMarkup(<ResourcesPanel lobby capacity={base} />)).toContain('It fits right now and starts at once.')
  const h = renderToStaticMarkup(<ResourcesPanel lobby capacity={{ ...base, above_default: true }} />)
  expect(h).toContain('Bigger than a default lab, so an approver decides before it starts.')
  expect(h).not.toContain('starts at once')
  expect(renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, above_default: true }} />)).toContain('Bigger than a default lab: it needs your approval.')
})

test('a namespace lab shows the namespace count', () => {
  const h = renderToStaticMarkup(<ResourcesPanel capacity={{ ...base, isolation: 'namespace', cluster }} />)
  expect(h).toContain('1 of 8 namespace labs running')
  expect(h).not.toContain('hosted labs running')
})
