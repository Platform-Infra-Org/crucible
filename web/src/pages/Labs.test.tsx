import { expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { MyLab } from '../types'
import { LabsPage } from './Labs'

let data: MyLab[] = []
vi.mock('../useFetch', () => ({ useFetch: () => ({ data, error: undefined, reload: () => {} }) }))
const render = () => renderToStaticMarkup(<MemoryRouter><LabsPage /></MemoryRouter>)

test('a row shows its state in words', () => {
  data = [{ id: 'a', team: 't', training: 'f101', module: 'm1', title: 'Lab', runtime: 'local', state: 'pending_approval', created_at: '2026-10-11T00:00:00Z', link: '/labs/a' }]
  const h = render()
  expect(h).toContain('Waiting for approval')
  expect(h).toContain('badge warn')
  expect(h).not.toContain('pending approval')
})

test('no labs says how to start one', () => {
  data = []
  const h = render()
  expect(h).toContain('No labs yet. Start one from a module')
  expect(h).toContain('href="/"')
  expect(h).toMatch(/<p class="muted empty"><span>No labs yet\..*<a [^>]*>Hearth<\/a>.*<\/span><\/p>/)
})

test('the header links to Connect your laptop, with or without labs', () => {
  for (const d of [[], [{ id: 'a', team: 't', training: 'f101', module: 'm1', title: 'Lab', runtime: 'local', state: 'ready', created_at: '2026-10-11T00:00:00Z', link: '/labs/a' }] as MyLab[]]) {
    data = d
    expect(render()).toMatch(/<h1>Labs<\/h1>.*<a class="button-link" href="\/connect"[^>]*>Connect your laptop<\/a>/)
  }
})
