import { expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { Approval } from '../types'
import { ApprovalsPage } from './Approvals'

const spend = { budget_usd: 10, cap_usd: 10, spent_usd: 1, committed_usd: 0 }
const a = {
  id: 'x1', requester: 't@x', requester_name: 'Tara', requester_smith: { level: 3, title: 'Smith' }, team: 'forge', training: 'f101', module: 'm1',
  lab_title: 'Lab', runtime: 'aws', hourly_usd: 1, estimate_usd: 2, ttl_s: 3600, tier: 'leader', over_cap: false, requested_at: '2026-10-11T00:00:00Z',
  team_spend: spend, program_spend: spend, recent: [], schedule: { name: '', text: '', open: true }, kind: 'request',
} as unknown as Approval
vi.mock('../useFetch', () => ({ useFetch: () => ({ data: [a], error: undefined, reload: () => {} }) }))
vi.mock('../me', () => ({ useMe: () => ({ me: { is_admin: true, user: { email: 'a@x' } } }) }))

test('the requester carries their smith rank', () => {
  const h = renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)
  expect(h).toContain('Tara <span class="muted">t@x</span> <span class="smith-mark l3">')
  expect(h).not.toMatch(/rank #|\btop |leaderboard/i)
})

test('over the account limit, the card says by how much and that only an admin can approve', () => {
  Object.assign(a, { over_cap: true, tier: 'admin', cap_reason: 'account', account_usd: 450.37, account_limit_usd: 600 })
  let h = renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)
  expect(h).toContain('Would pass the account&#x27;s monthly limit ($450.37 of $600.00): only an admin can approve it.')
  expect(h).not.toContain('would pass a budget cap')
  Object.assign(a, { cap_reason: 'team' })
  h = renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)
  expect(h).toContain('would pass a budget cap: approving is an audited admin override')
})

test('the size panel shows only when the request carries capacity', () => {
  delete (a as { capacity?: unknown }).capacity
  expect(renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)).not.toContain('Most per lab')
  const r = { cpu: '1500m', memory: '3Gi', cpu_limit: '2', memory_limit: '4Gi', storage: '10Gi', pods: '8' }
  Object.assign(a, { capacity: { requested: r, ceiling: r, fits: true, above_default: false, over_ceiling: false } })
  expect(renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)).toContain('Most per lab')
})

test('a request for Crucible\'s cluster reads as free there, not as $0.00 of AWS', () => {
  const r = { cpu: '3', memory: '6Gi', cpu_limit: '8', memory_limit: '12Gi', storage: '20Gi', pods: '60' }
  Object.assign(a, { runtime: 'cluster', hourly_usd: 0, estimate_usd: 0, ttl_s: 7200, capacity: { requested: r, ceiling: r, fits: true, above_default: true, over_ceiling: false } })
  const h = renderToStaticMarkup(<MemoryRouter><ApprovalsPage /></MemoryRouter>)
  expect(h).toContain("Free: runs on Crucible&#x27;s cluster for 2h")
  expect(h).not.toContain('$0.00/h')
})
