import { expect, test, vi } from 'vitest'
import { PerPath } from './PerPath'

let pathname = '/a'
vi.mock('react-router', () => ({ useLocation: () => ({ pathname }) }))

test('the page is keyed by the path, so a new path remounts it', () => {
  const key = (p: string) => { pathname = p; return (PerPath({ children: null }) as { key: string }).key }
  expect(key('/p/t/x/m/a/read/1')).toBe('/p/t/x/m/a/read/1')
  expect(key('/p/t/x/m/a/read/2')).not.toBe(key('/p/t/x/m/a/read/1'))
})
