import { describe, expect, test } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { ApiError } from '../api'
import { ErrorBox } from './ErrorBox'

const html = (s: number) => renderToStaticMarkup(<MemoryRouter><ErrorBox error={new ApiError(s, 'x')} /></MemoryRouter>)

describe('ErrorBox', () => {
  test('offers Try again for a server error or a lost connection, not for a 4xx', () => {
    expect(html(500)).toContain('Try again')
    expect(html(0)).toContain('Try again')
    expect(html(404)).not.toContain('Try again')
    expect(html(423)).not.toContain('Try again')
  })
  test('a locked module is a state: Not open yet, no error styling, back link as given', () => {
    const h = renderToStaticMarkup(<MemoryRouter><ErrorBox error={new ApiError(423, 'x')} back={{ to: '/p/t/x', label: 'Back to the training' }} /></MemoryRouter>)
    expect(h).toContain('Not open yet')
    expect(h).toContain('This module is still locked.')
    expect(h).not.toContain('class="error"')
    expect(h).toContain('href="/p/t/x"')
    expect(h).toContain('Back to the training')
    expect(html(423)).toContain('Back to the Hearth')
  })
})
