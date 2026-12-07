import { describe, expect, test } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { ClusterPick } from './ClusterPick'
import { ReleaseHealth } from './ReleaseHealth'

describe('cluster labs', () => {
  test('the picker names each context with its server, and a cluster-wide lab asks for consent', () => {
    const h = renderToStaticMarkup(<ClusterPick contexts={[{ name: 'kind-dev', server: '127.0.0.1:52011' }]} value="kind-dev" onChange={() => {}}
      clusterWide consent={false} onConsent={() => {}} />)
    expect(h).toContain('<option value="kind-dev" selected="">kind-dev · 127.0.0.1:52011</option>')
    expect(h).toContain('cluster-wide resources')
    expect(h).toContain('type="checkbox"')
  })
  test('Crucible\'s cluster is a named option with no consent box; the agent\'s contexts keep name and server', () => {
    const cs = [{ name: 'crucible-hosted', server: '', hosted: true }, { name: 'kind-dev', server: '127.0.0.1:1' }]
    const h = renderToStaticMarkup(<ClusterPick contexts={cs} value="crucible-hosted" onChange={() => {}} clusterWide consent={false} onConsent={() => {}} />)
    expect(h.indexOf('Crucible&#x27;s cluster · nothing to install')).toBeGreaterThan(-1)
    expect(h.indexOf('Crucible&#x27;s cluster')).toBeLessThan(h.indexOf('kind-dev · 127.0.0.1:1'))
    expect(h).not.toContain('type="checkbox"')
    const only = renderToStaticMarkup(<MemoryRouter><ClusterPick contexts={cs.slice(0, 1)} value="" onChange={() => {}} clusterWide={false} consent onConsent={() => {}} /></MemoryRouter>)
    expect(only).not.toContain('crucible agent cluster up')
    expect(only).toContain('To run it on a cluster of your own') // spec §5: the agent is a note under the picker, not a blocker
    expect(only).toContain('href="/connect"')
    expect(h).not.toContain('To run it on a cluster of your own') // the agent's clusters are already listed
    expect(renderToStaticMarkup(<ClusterPick contexts={cs} value="kind-dev" onChange={() => {}} clusterWide consent={false} onConsent={() => {}} />)).toContain('type="checkbox"')
  })
  test('no contexts says how to get one', () => {
    const h = renderToStaticMarkup(<ClusterPick contexts={[]} value="" onChange={() => {}} clusterWide={false} consent onConsent={() => {}} />)
    expect(h).toContain('crucible agent cluster up')
    expect(h).not.toContain('No cluster?') // the sentence before already says so
  })
  test('health lists each release and what is not ready, in words', () => {
    const h = renderToStaticMarkup(<ReleaseHealth health={{ releases: [{ name: 'forge', status: 'progressing', unready: ['deployment/forge: 1 of 2 ready'] }] }} />)
    expect(h).toContain('forge')
    expect(h).toContain('Starting')
    expect(h).toContain('deployment/forge: 1 of 2 ready')
  })
  test('a failing release gets the danger badge, a starting one does not', () => {
    const h = renderToStaticMarkup(<ReleaseHealth health={{ releases: [{ name: 'a', status: 'failing', unready: [] }, { name: 'b', status: 'progressing', unready: [] }] }} />)
    expect(h).toContain('<span class="badge failing">Failing</span>')
    expect(h).toContain('<span class="badge in_progress">Starting</span>')
  })
})
