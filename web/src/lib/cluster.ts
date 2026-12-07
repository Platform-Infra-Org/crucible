import type { CapacityView, KubeContext } from '../types'

const KEY = 'crucible.kubeContext'

/** The context name that means Crucible's own cluster (labs.HostedContext). */
export const HOSTED_CONTEXT = 'crucible-hosted'

// rememberContext keeps the last cluster picked, in this browser only (a convenience; the agent's list is the truth).
export function rememberContext(name: string) {
  try { localStorage.setItem(KEY, name) } catch { /* private window */ }
}

export function rememberedContext(): string | null {
  try { return localStorage.getItem(KEY) } catch { return null }
}

// pickContext preselects the remembered context if it is still offered (Crucible's cluster or one the agent reports),
// or the only one there is.
export function pickContext(contexts: KubeContext[], remembered: string | null): string {
  if (remembered && contexts.some((c) => c.name === remembered)) return remembered
  return contexts.length === 1 ? contexts[0].name : ''
}

const offered = (contexts: KubeContext[], name: string) => name !== '' && contexts.some((c) => c.name === name)
const isHosted = (contexts: KubeContext[], pick: string) => !!contexts.find((c) => c.name === pick)?.hosted

// keepPick keeps the current pick while the agent still reports it; a context that vanished un-picks (preselect again).
export function keepPick(contexts: KubeContext[], current: string, remembered: string | null): string {
  return offered(contexts, current) ? current : pickContext(contexts, remembered)
}

// clusterReady: a cluster lab starts only on a context the server offers now, and a cluster-wide one on the trainee's
// own cluster only with consent (Crucible's cluster is a private vCluster per lab, so it needs none).
export function clusterReady(contexts: KubeContext[], pick: string, clusterWide: boolean, consent: boolean): boolean {
  return offered(contexts, pick) && (!clusterWide || isHosted(contexts, pick) || consent)
}

// keepAsking: the lab page re-asks while the agent is away, and for a cluster lab while there is no usable pick (the
// agent may connect before it reports its contexts, and a new context may appear), so nothing needs a reload.
export function keepAsking(info: { runtime: string; runtime_ready: boolean; contexts?: KubeContext[] }, pick: string): boolean {
  return !info.runtime_ready || (info.runtime === 'cluster' && !offered(info.contexts ?? [], pick))
}

// hostedGate: what a lab's size means for starting it on the pick. 'approval': bigger than a default lab on Crucible's
// cluster, so it waits for an approver; 'too-big': past the per-lab limit there, so it can't start. A trainee's own
// cluster ignores the size ('').
export function hostedGate(contexts: KubeContext[], pick: string, cap?: CapacityView): '' | 'approval' | 'too-big' {
  if (!cap || !isHosted(contexts, pick)) return ''
  return cap.over_ceiling ? 'too-big' : cap.above_default ? 'approval' : ''
}

// showSize: the lobby's size panel is about Crucible's cluster, so it hides once the trainee picks a cluster of their own.
export const showSize = (contexts: KubeContext[], pick: string) => pick === '' || isHosted(contexts, pick)
