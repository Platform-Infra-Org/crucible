import { expect, test, vi } from 'vitest'
import { openLabWeb } from './labWeb'

const tab = () => ({ opener: 'x' as unknown, location: { href: '' }, close: vi.fn() })

test('opens the tab first, then sends it to the address', async () => {
  const t = tab()
  const post = vi.fn().mockResolvedValue({ url: 'https://a.example/_crucible/enter?t=1' })
  await openLabWeb('l1', 'argo cd', { post, open: () => t, fail: vi.fn() })
  expect(post).toHaveBeenCalledWith('/api/labs/l1/web/argo%20cd')
  expect(t.location.href).toBe('https://a.example/_crucible/enter?t=1')
  expect(t.opener).toBeNull()
  expect(t.close).not.toHaveBeenCalled()
})

test('a failed call closes the tab and shows the reason', async () => {
  const t = tab(); const fail = vi.fn()
  await openLabWeb('l1', 'argocd', { post: () => Promise.reject(new Error('The lab is not ready')), open: () => t, fail })
  expect(t.close).toHaveBeenCalled()
  expect(t.location.href).toBe('')
  expect(fail).toHaveBeenCalledWith('The lab is not ready')
})
