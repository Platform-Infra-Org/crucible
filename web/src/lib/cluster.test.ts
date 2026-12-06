import { describe, expect, test } from 'vitest'
import type { CapacityView } from '../types'
import { clusterReady, hostedGate, keepAsking, keepPick, pickContext, showSize } from './cluster'

describe('picking a cluster', () => {
  const cs = [{ name: 'kind-dev', server: '127.0.0.1:1' }, { name: 'prod-eks', server: 'x.eks.amazonaws.com' }]
  test('the last choice when it is still there, else nothing chosen', () => {
    expect(pickContext(cs, 'prod-eks')).toBe('prod-eks')
    expect(pickContext(cs, 'gone')).toBe('')
    expect(pickContext([cs[0]], null)).toBe('kind-dev') // one context: take it
    expect(pickContext(cs, null)).toBe('')
  })
})

describe('the lab page and the agent', () => {
  const cs = [{ name: 'kind-dev', server: '127.0.0.1:1' }, { name: 'prod-eks', server: 'x.eks.amazonaws.com' }]
  test('a pick holds while the agent reports it; a vanished one un-picks', () => {
    expect(keepPick(cs, 'prod-eks', null)).toBe('prod-eks')
    expect(keepPick([cs[0]], 'prod-eks', null)).toBe('kind-dev') // gone: preselect again (the only one)
    expect(keepPick(cs, 'gone', null)).toBe('')
  })
  test('a cluster lab can start only on a context the agent reports, and a cluster-wide one with consent', () => {
    expect(clusterReady(cs, 'kind-dev', false, false)).toBe(true)
    expect(clusterReady([cs[1]], 'kind-dev', false, false)).toBe(false)
    expect(clusterReady(cs, '', false, false)).toBe(false)
    expect(clusterReady(cs, 'kind-dev', true, false)).toBe(false)
    expect(clusterReady(cs, 'kind-dev', true, true)).toBe(true)
  })
  test('Crucible\'s cluster needs no consent; the hosted-only list preselects it', () => {
    const hs = [{ name: 'crucible-hosted', server: '', hosted: true }, cs[0]]
    expect(clusterReady(hs, 'crucible-hosted', true, false)).toBe(true)
    expect(clusterReady(hs, 'kind-dev', true, false)).toBe(false)
    expect(pickContext([hs[0]], null)).toBe('crucible-hosted')
  })
  test('the page asks again while the agent is away, or a cluster lab has nothing usable to pick', () => {
    expect(keepAsking({ runtime: 'local', runtime_ready: false }, '')).toBe(true)
    expect(keepAsking({ runtime: 'local', runtime_ready: true }, '')).toBe(false)
    expect(keepAsking({ runtime: 'cluster', runtime_ready: true, contexts: [] }, '')).toBe(true) // the agent said hello before its contexts
    expect(keepAsking({ runtime: 'cluster', runtime_ready: true, contexts: cs }, '')).toBe(true) // nothing picked yet: a new one may appear
    expect(keepAsking({ runtime: 'cluster', runtime_ready: true, contexts: cs }, 'kind-dev')).toBe(false)
  })
})

describe('a lab\'s size on Crucible\'s cluster', () => {
  const hs = [{ name: 'crucible-hosted', server: '', hosted: true }, { name: 'kind-dev', server: '127.0.0.1:1' }]
  const r = { cpu: '3', memory: '6Gi', cpu_limit: '8', memory_limit: '12Gi', storage: '20Gi', pods: '60' }
  const cap = (o: Partial<CapacityView>): CapacityView => ({ isolation: 'vcluster', requested: r, ceiling: r, fits: true, above_default: false, over_ceiling: false, ...o })
  test('on Crucible\'s cluster a bigger lab asks for approval and one over the limit can\'t start; on your own the size means nothing', () => {
    expect(hostedGate(hs, 'crucible-hosted', cap({}))).toBe('')
    expect(hostedGate(hs, 'crucible-hosted', cap({ above_default: true }))).toBe('approval')
    expect(hostedGate(hs, 'crucible-hosted', cap({ above_default: true, over_ceiling: true }))).toBe('too-big')
    expect(hostedGate(hs, 'kind-dev', cap({ over_ceiling: true }))).toBe('')
    expect(hostedGate(hs, '', cap({ over_ceiling: true }))).toBe('')
    expect(hostedGate(hs, 'crucible-hosted', undefined)).toBe('')
  })
  test('the size panel shows until the trainee picks a cluster of their own', () => {
    expect(showSize(hs, '')).toBe(true)
    expect(showSize(hs, 'crucible-hosted')).toBe(true)
    expect(showSize(hs, 'kind-dev')).toBe(false)
  })
})
