import type { Isolation, ResourcesView } from '../types'

const SUFFIX: Record<string, number> = {
  m: 1e-3, k: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15,
  Ki: 1024, Mi: 1024 ** 2, Gi: 1024 ** 3, Ti: 1024 ** 4, Pi: 1024 ** 5,
}

/** quantity turns a Kubernetes quantity string ("1500m", "3Gi", "8") into a number; NaN when it is not one. */
export function quantity(s: string): number {
  const m = /^([0-9]*\.?[0-9]+)([a-zA-Z]*)$/.exec(s.trim())
  if (!m) return NaN
  if (m[2] === '') return Number(m[1])
  return m[2] in SUFFIX ? Number(m[1]) * SUFFIX[m[2]] : NaN
}

const trim = (n: number) => String(Math.round(n * 100) / 100)

export const fmtCPU = (milli: number) => (Number.isFinite(milli) ? `${trim(milli / 1000)} CPU` : '—')
export const fmtBytes = (b: number) => (!Number.isFinite(b) ? '—' : b >= 1024 ** 3 ? `${trim(b / 1024 ** 3)} GiB` : `${trim(b / 1024 ** 2)} MiB`)

export type ResourceField = keyof ResourcesView

/** overCeiling names the fields where a lab asks for more than one hosted lab may have. */
export function overCeiling(req: ResourcesView, ceil: ResourcesView): Record<ResourceField, boolean> {
  const over = (k: ResourceField) => quantity(req[k]) > quantity(ceil[k])
  return { cpu: over('cpu'), memory: over('memory'), cpu_limit: over('cpu_limit'), memory_limit: over('memory_limit'), storage: over('storage'), pods: over('pods') }
}

/** kindWords names a hosted lab's kind for people. */
export const kindWords = (i: Isolation) => (i === 'namespace' ? 'Namespace' : 'vCluster')

/** fmtQty writes a CPU or memory quantity string in words ("250m" is "0.25 CPU", "512Mi" is "512 MiB"). */
export const fmtCPUQty = (s: string) => fmtCPU(quantity(s) * 1000)
export const fmtMemQty = (s: string) => fmtBytes(quantity(s))

/** pct rounds a percentage for a sentence: whole numbers, and "under 1%" for a sliver rather than "0%". */
export const pct = (n: number) => (!Number.isFinite(n) ? '—' : n > 0 && n < 1 ? 'under 1%' : `${Math.round(n)}%`)

/** liveWords is what a lab uses right now, in a sentence; null live is the unavailable notice. */
export const liveWords = (l: { cpu: string; memory: string } | null) =>
  l ? `Using ${fmtCPUQty(l.cpu)} and ${fmtMemQty(l.memory)} right now.` : "Live use isn't available on this cluster."
