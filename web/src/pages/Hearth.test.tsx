import { describe, expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { Hearth } from './Hearth'

const cards = [
  { team: 't', team_name: 'Team', training: 'a', title: 'Alpha', description: '', percent: 40, available: true },
  { team: 't', team_name: 'Team', training: 'b', title: 'Beta', description: '', percent: 100, available: true },
]
const mod = (complete: boolean, status: string) => [{ id: 'm', title: 'M', locked: false, complete, items: [{ kind: 'reading', id: 'r', title: 'Intro', status }] }]
const forge = { smith: { xp: 1, level: 1, title: 'Bellows Hand', next: null }, swords: [{ training: 'a', title: 'Alpha', level: 2, rank: 'Tempered', percent: 40, next: null }], badges: [], rank_up: { smith: null, swords: [] } }
vi.mock('../me', () => ({ useMe: () => ({ me: { user: { name: 'Ada', email: 'a@x' } } }), useCalm: () => true }))
vi.mock('../useFetch', () => ({
  useFetch: (url: string | null) => ({
    error: undefined,
    data: url === '/api/programs' ? cards : url === '/api/me/forge' ? forge : url?.endsWith('/a') ? { modules: mod(false, 'in_progress') } : url?.endsWith('/b') ? { modules: mod(true, 'complete') } : undefined,
  }),
}))

describe('Hearth', () => {
  test('trainings lead, each with its sword and next step; the craft card follows', () => {
    const h = renderToStaticMarkup(<MemoryRouter><Hearth /></MemoryRouter>)
    expect(h.indexOf('Alpha')).toBeLessThan(h.indexOf('Your craft'))
    expect(h).toContain('sword: <strong>Tempered</strong>')
    expect(h).toContain('Continue: Intro')
    expect(h).toContain('Finished.')
    expect(h).not.toContain('sword-list')
  })
})
