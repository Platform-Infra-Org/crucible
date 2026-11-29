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
})
