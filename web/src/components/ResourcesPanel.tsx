import type { CapacityView, ResourcePair, ResourcesView } from '../types'
import { fmtBytes, fmtCPU, overCeiling, quantity } from '../lib/resources'

const cpu = (s: string) => fmtCPU(quantity(s) * 1000)
const mem = (s: string) => fmtBytes(quantity(s))
const cores = (milli: number) => fmtCPU(milli).replace(/ CPU$/, '') // "2 of 8 CPU": the unit once

// One row of the cluster's room: a captioned meter and its words for CPU, then for memory, so no bar stands alone.
function Room({ label, used, total }: { label: string; used: ResourcePair; total: ResourcePair }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <span className="room-pair">CPU {total.cpu_milli > 0 && <meter aria-label={`${label}: CPU`} min={0} max={total.cpu_milli} value={used.cpu_milli} />} {cores(used.cpu_milli)} of {fmtCPU(total.cpu_milli)}</span>
        <span className="room-pair">Memory {total.memory_bytes > 0 && <meter aria-label={`${label}: memory`} min={0} max={total.memory_bytes} value={used.memory_bytes} />} {fmtBytes(used.memory_bytes)} of {fmtBytes(total.memory_bytes)}</span>
      </dd>
    </>
  )
}

// verdict: what the lab's size means, in one or two sentences from the reader's side (the trainee in the lobby, the
// approver on the card). A refusal comes first and says it all; the lobby also says when nothing stands in the way.
function verdict(c: CapacityView, lobby: boolean): string[] {
  const out: string[] = []
  if (c.over_ceiling) {
    return [lobby ? "Too big for Crucible's cluster: it asks for more than one lab may have. Tell the training's editors, or pick a cluster of your own."
      : "It asks for more than one lab may have, so it can't start on Crucible's cluster even if approved."]
  }
  if (!c.fits) {
    out.push(lobby ? "Crucible's cluster has no room for it right now. Try again later, or pick a cluster of your own."
      : 'No room right now: approved now, it fails to start; the trainee can start it again within an hour without asking.')
  }
  if (c.above_default) out.push(lobby ? 'Bigger than a default lab, so an approver decides before it starts.' : 'Bigger than a default lab: it needs your approval.')
  if (lobby && out.length === 0) out.push('It fits right now and starts at once.')
  return out
}

/** ResourcesPanel: what a hosted lab asks for beside the most one may have, what that means, and, for those who may
 *  approve, the room left on the cluster. */
export function ResourcesPanel({ capacity: c, lobby = false }: { capacity: CapacityView; lobby?: boolean }) {
  const over = overCeiling(c.requested, c.ceiling)
  const rows: [keyof ResourcesView, string, (s: string) => string][] = [
    ['cpu', 'CPU reserved', cpu], ['memory', 'Memory reserved', mem], ['cpu_limit', 'CPU limit', cpu],
    ['memory_limit', 'Memory limit', mem], ['pods', 'Pods', (s) => s], ['storage', 'Storage', mem],
  ]
  const k = c.cluster
  const ok = !c.over_ceiling && c.fits && (lobby || !c.above_default)
  return (
    <section className="panel resources" aria-label="Resources">
      <h5>Size on Crucible&apos;s cluster</h5>
      <div role="status">{verdict(c, lobby).map((v) => <p key={v} className={ok ? 'muted' : 'warn'}>{v}</p>)}</div>
      <div className="table-wrap">
        <table className="grid resources-table">
          <thead><tr><th scope="col"><span className="sr-only">Resource</span></th><th scope="col">Asks for</th><th scope="col">Most per lab</th></tr></thead>
          <tbody>
            {rows.map(([f, label, fmt]) => (
              <tr key={f}><th scope="row">{label}</th><td>{fmt(c.requested[f])}{over[f] && <strong className="warn"> · Over the limit</strong>}</td><td>{fmt(c.ceiling[f])}</td></tr>
            ))}
          </tbody>
        </table>
      </div>
      {k && (
        <>
          <p>It reserves {cpu(c.requested.cpu)} and {mem(c.requested.memory)}; {fmtCPU(k.free.cpu_milli)} and {fmtBytes(k.free.memory_bytes)} are free now.</p>
          <dl className="facts room">
            <Room label="Reserved by labs" used={k.labs} total={k.allocatable} />
            <Room label="Reserved by Crucible" used={k.crucible} total={k.allocatable} />
            <Room label="Reserved by the system" used={k.system} total={k.allocatable} />
            <Room label="Free" used={k.free} total={k.allocatable} />
            <dt>{c.isolation === 'namespace' ? 'Namespace labs' : 'Hosted labs'}</dt>
            <dd>{c.isolation === 'namespace' ? `${k.namespace_running} of ${k.namespace_max} namespace labs running` : `${k.hosted_running} of ${k.hosted_max} hosted labs running`}</dd>
          </dl>
        </>
      )}
    </section>
  )
}
