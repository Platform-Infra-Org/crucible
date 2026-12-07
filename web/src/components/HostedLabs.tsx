import { useFetch } from '../useFetch'
import type { HostedLab } from '../types'
import { fmtCPUQty, fmtMemQty, kindWords } from '../lib/resources'

const pair = (p: { cpu: string; memory: string } | null) => (p ? `${fmtCPUQty(p.cpu)} · ${fmtMemQty(p.memory)}` : 'unknown')

export function HostedLabsTable({ labs }: { labs: HostedLab[] }) {
  return (
    <section className="panel" aria-labelledby="hosted-labs">
      <h2 id="hosted-labs">Labs on Crucible&apos;s cluster</h2>
      {labs.length === 0 ? <p className="muted empty"><span>No labs are running there now.</span></p> : (
        <div className="table-wrap">
          <table className="grid resources-table">
            <thead><tr><th scope="col">Lab</th><th scope="col">Who</th><th scope="col">Kind</th><th scope="col">Reserved</th><th scope="col">In use now</th></tr></thead>
            <tbody>
              {labs.map((l) => (
                <tr key={l.id}><th scope="row">{l.title}</th><td>{l.user}</td><td>{kindWords(l.isolation)}</td><td>{pair(l.reserved)}</td>
                  <td>{l.live ? pair(l.live) : 'not available'}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

/** HostedLabs is the approver's list; a 403 (not an approver), a 404 (Crucible's cluster isn't offered) or any error renders nothing. */
export function HostedLabs() {
  const { data } = useFetch<HostedLab[]>('/api/labs/hosted', 15_000)
  return data ? <HostedLabsTable labs={data} /> : null
}
