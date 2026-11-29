import { Link } from 'react-router'
import { ApiError } from '../api'

export function ErrorBox({ error, back }: { error: ApiError; back?: { to: string; label: string } }) {
  const locked = error.status === 423 // a state, not a fault
  const retry = !(error.status >= 400 && error.status < 500) // a 4xx will not change on its own; the rest may
  return (
    <div className="center">
      <div>
        <h2>{locked ? 'Not open yet' : 'The forge sputtered'}</h2>
        {locked ? <p>This module is still locked. Finish the modules before it first; the training shows which.</p> : <p className="error">{error.message}</p>}
        <div className="row">
          <Link className="action back" to={back?.to ?? '/'}>{back?.label ?? 'Back to the Hearth'}</Link>
          {retry && <button type="button" className="ghost" onClick={() => window.location.reload()}>Try again</button>}
        </div>
      </div>
    </div>
  )
}
