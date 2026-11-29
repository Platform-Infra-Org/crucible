import { Link } from 'react-router'
import { ApiError } from '../api'

export function ErrorBox({ error }: { error: ApiError }) {
  const msg = error.status === 423 ? 'Finish the earlier modules first.' : error.message
  const retry = !(error.status >= 400 && error.status < 500) // a 4xx will not change on its own; the rest may
  return (
    <div className="center">
      <div>
        <h2>The forge sputtered</h2>
        <p className="error">{msg}</p>
        <div className="row">
          <Link className="action back" to="/">Back to the Hearth</Link>
          {retry && <button type="button" className="ghost" onClick={() => window.location.reload()}>Try again</button>}
        </div>
      </div>
    </div>
  )
}
