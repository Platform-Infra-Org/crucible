import type { ResourcesView } from '../types'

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
