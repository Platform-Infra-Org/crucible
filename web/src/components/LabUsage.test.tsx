import { expect, test } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { LabUsage } from './LabUsage'
import { HostedLabsTable } from './HostedLabs'
import type { LabUsage as U } from '../types'

const usage: U = {
  isolation: 'namespace', reserved: { cpu: '2', memory: '4Gi', cpu_limit: '4', memory_limit: '8Gi', storage: '10Gi', pods: '20' },
  requested: { cpu: '250m', memory: '512Mi', pods: '3', storage: '1Gi' }, live: { cpu: '100m', memory: '256Mi' }, share: { cpu_percent: 12.6, memory_percent: 0.2 },
}

test('the panel: kind and live words (not a live region: they change on every poll), captioned meters, share', () => {
  const h = renderToStaticMarkup(<LabUsage usage={usage} />)
  expect(h).toContain('What this lab uses')
  expect(h).toContain('Namespace lab. Using 0.1 CPU and 256 MiB right now.')
  expect(h).not.toContain('role="status"')
  expect(h).not.toContain('aria-live')
  expect(h.match(/<meter/g)).toHaveLength(2)
  expect(h).toContain('aria-valuetext="0.25 CPU of 2 CPU reserved"')
  expect(h).toContain('aria-valuetext="512 MiB of 4 GiB reserved"')
  expect(h).toContain('0.25 CPU of 2 CPU reserved')
  expect(h).toContain('3 of 20')
  expect(h).toContain('13% of Crucible&#x27;s cluster CPU and under 1% of its memory')
})

test('an unreadable quantity gives the meters numbers, not NaN', () => {
  const h = renderToStaticMarkup(<LabUsage usage={{ ...usage, reserved: { ...usage.reserved, cpu: 'lots' }, requested: { ...usage.requested, memory: '' } }} />)
  expect(h).not.toContain('NaN')
})

test('no metrics says so', () => {
  expect(renderToStaticMarkup(<LabUsage usage={{ ...usage, isolation: 'vcluster', live: null }} />)).toContain("vCluster lab. Live use isn&#x27;t available on this cluster.")
})

test('hosted labs table: rows, unknown in words, empty state', () => {
  const h = renderToStaticMarkup(<HostedLabsTable labs={[
    { id: '1', title: 'Heat', user: 'a@x', isolation: 'vcluster', reserved: { cpu: '1', memory: '2Gi' }, requested: null, live: { cpu: '50m', memory: '100Mi' } },
    { id: '2', title: 'Cool', user: 'b@x', isolation: 'namespace', reserved: null, requested: null, live: null }]} />)
  expect(h).toContain('<td>vCluster</td><td>1 CPU · 2 GiB</td><td>0.05 CPU · 100 MiB</td>')
  expect(h).toContain('<td>unknown</td><td>not available</td>')
  expect(renderToStaticMarkup(<HostedLabsTable labs={[]} />)).toContain('No labs are running there now.')
})
