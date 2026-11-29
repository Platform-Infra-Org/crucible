import { Link } from 'react-router'
import { useFetch } from '../useFetch'
import type { MyLab } from '../types'
import { ErrorBox } from '../components/ErrorBox'
import { Loader } from '../components/Loader'
import { labStateBadge, labStateWords } from '../lib/labState'

const active = ['pending_approval', 'provisioning', 'ready', 'destroying', 'asleep', 'waking']
const when = (s: string) => new Date(s).toLocaleString()

export function LabsPage() {
  const { data, error } = useFetch<MyLab[]>('/api/labs', 15_000)
  if (error) return <ErrorBox error={error} />
  if (!data) return <Loader label="Finding your labs…" />
  return (
    <section className="page">
      <div className="row">
        <h1>Labs</h1>
        <span className="spacer" />
        {/* where people go to run a lab, so the way to pair their laptop is here too */}
        <Link className="button-link" to="/connect">Connect your laptop</Link>
      </div>
      {data.length === 0 ? <p className="muted empty"><span>No labs yet. Start one from a module of a training on your <Link to="/">Hearth</Link>; it shows here while it runs and after it ends.</span></p> : (
        <div className="table-wrap"><table className="grid">
          <thead><tr><th>Lab</th><th>Training</th><th>State</th><th>Started</th><th>Ends</th><th /></tr></thead>
          <tbody>
            {data.map((l) => (
              <tr key={l.id}>
                <td>{l.title}</td>
                <td>{l.training}</td>
                <td><span className={`badge ${labStateBadge(l.state)}`}>{labStateWords[l.state]}</span></td>
                <td>{when(l.created_at)}</td>
                <td>{l.ends_at && active.includes(l.state) ? when(l.ends_at) : ''}</td>
                <td><Link className="action" to={l.link}>Open</Link></td>
              </tr>
            ))}
          </tbody>
        </table></div>
      )}
    </section>
  )
}
