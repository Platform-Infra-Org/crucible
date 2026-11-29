import { describe, expect, test, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'

vi.mock('../useFetch', () => ({ useFetch: () => ({ data: { online: false }, error: null, reload: () => {} }) }))

const { ConnectPage } = await import('./Connect')

describe('Connect your laptop', () => {
  const out = renderToStaticMarkup(<ConnectPage />)
  test('status comes right after the heading', () => {
    expect(out).toMatch(/<\/h1><p class="muted" role="status">○ No agent connected yet\./)
  })
  test('three steps, with a placeholder where the command will appear', () => {
    expect(out.match(/<li>/g)).toHaveLength(3)
    expect(out).toContain('The command appears here once you generate a token.')
    expect(out).not.toContain('make build')
  })
  test('the generate button sits on its own line under step 2, not inside its sentence', () => {
    expect(out).toMatch(/one agent runs per account\.<p><button class="primary">Generate pairing token<\/button><\/p>/)
  })
  test('cluster labs sit in a disclosure; revoke comes last', () => {
    expect(out).toContain('<details class="lab-settings"><summary>Cluster labs</summary>')
    expect(out.indexOf('Cluster labs')).toBeLessThan(out.indexOf('Lost a laptop'))
    expect(out).toContain('Lost a laptop, or done with labs?')
    expect(out).toContain('Revoke pairing')
  })
})
