import { describe, expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'

vi.mock('../App', () => ({ useMe: () => ({ me: { teams: [], is_admin: false, user: { name: 'T', email: 't@x', avatar: '' } } }) }))
vi.mock('./UserMenu', () => ({ UserMenu: () => null }))
vi.mock('./HelpLink', () => ({ HelpLink: () => null }))
import { Nav } from './Nav'

describe('Nav', () => {
  test('leaves Settings and Connect your laptop to the user card', () => {
    const html = renderToStaticMarkup(<MemoryRouter><Nav /></MemoryRouter>)
    expect(html).toContain('href="/docs"')
    expect(html).not.toContain('href="/settings"')
    expect(html).not.toContain('href="/connect"')
  })
})
