import { expect, test } from 'vitest'
import { fmtBytes, fmtCPU, overCeiling, quantity } from './resources'

test('quantities parse', () => {
  expect(quantity('1500m')).toBe(1.5)
  expect(quantity('8')).toBe(8)
  expect(quantity('2k')).toBe(2000)
  expect(quantity('3M')).toBe(3e6)
  expect(quantity('1G')).toBe(1e9)
  expect(quantity('1T')).toBe(1e12)
  expect(quantity('1Ki')).toBe(1024)
  expect(quantity('2Mi')).toBe(2 * 1024 ** 2)
  expect(quantity('3Gi')).toBe(3 * 1024 ** 3)
  expect(quantity('1Ti')).toBe(1024 ** 4)
  expect(quantity('0.5')).toBe(0.5)
  expect(quantity('lots')).toBeNaN()
})

test('formatting', () => {
  expect(fmtCPU(1500)).toBe('1.5 CPU')
  expect(fmtCPU(500)).toBe('0.5 CPU')
  expect(fmtBytes(3221225472)).toBe('3 GiB')
  expect(fmtBytes(2.5 * 1024 ** 3)).toBe('2.5 GiB')
  expect(fmtCPU(NaN)).toBe('—')
  expect(fmtBytes(NaN)).toBe('—')
  expect(fmtBytes(512 * 1024 ** 2)).toBe('512 MiB')
})

test('over the ceiling, per field', () => {
  const c = { cpu: '2', memory: '4Gi', cpu_limit: '4', memory_limit: '8Gi', storage: '40', pods: '20' }
  const o = overCeiling({ ...c, cpu: '2500m', memory: '3Gi', storage: '50' }, c)
  expect(o).toMatchObject({ cpu: true, memory: false, storage: true, pods: false })
})

import { fmtCPUQty, fmtMemQty, kindWords, liveWords, pct } from './resources'

test('quantities in words, kinds, percent rounding, live line', () => {
  expect(fmtCPUQty('250m')).toBe('0.25 CPU')
  expect(fmtMemQty('512Mi')).toBe('512 MiB')
  expect(fmtMemQty('1Gi')).toBe('1 GiB')
  expect(kindWords('namespace')).toBe('Namespace')
  expect(kindWords('vcluster')).toBe('vCluster')
  expect(pct(12.6)).toBe('13%')
  expect(pct(0.2)).toBe('under 1%')
  expect(pct(0)).toBe('0%')
  expect(liveWords({ cpu: '100m', memory: '256Mi' })).toBe('Using 0.1 CPU and 256 MiB right now.')
  expect(liveWords(null)).toBe("Live use isn't available on this cluster.")
})
