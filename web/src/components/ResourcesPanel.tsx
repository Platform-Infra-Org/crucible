import type { CapacityView, ResourcePair, ResourcesView } from '../types'
import { fmtBytes, fmtCPU, overCeiling, quantity } from '../lib/resources'

const cpu = (s: string) => fmtCPU(quantity(s) * 1000)
const mem = (s: string) => fmtBytes(quantity(s))

function Meter({ label, used, total }: { label: string; used: ResourcePair; total: ResourcePair }) {
  const text = `${fmtCPU(used.cpu_milli)} of ${fmtCPU(total.cpu_milli)} · ${fmtBytes(used.memory_bytes)} of ${fmtBytes(total.memory_bytes)}`
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <meter aria-label={`${label}: CPU`} min={0} max={total.cpu_milli} value={used.cpu_milli} />{' '}
        <meter aria-label={`${label}: memory`} min={0} max={total.memory_bytes} value={used.memory_bytes} /> {text}
      </dd>
    </>
  )
}

/** ResourcesPanel: what a hosted lab asks for beside the most one may have, and, for those who may approve, the room left. */
export function ResourcesPanel({ capacity: c, lobby }: { capacity: CapacityView; lobby?: boolean }) {
  const over = overCeiling(c.requested, c.ceiling)
  const rows: [keyof ResourcesView, string, (s: string) => string][] = [
    ['cpu', 'CPU reserved', cpu], ['memory', 'Memory reserved', mem], ['cpu_limit', 'CPU limit', cpu],
    ['memory_limit', 'Memory limit', mem], ['pods', 'Pods', (s) => s], ['storage', 'Storage', (s) => `${s} GiB`],
  ]
  const k = c.cluster
  const where = lobby ? "On Crucible's cluster " : ''
  return (
    <section className="panel resources" aria-label="Resources">
      <h5>Size on Crucible&apos;s cluster</h5>
      <div className="resources-grid">
        <dl className="facts">
          <dt><strong>Asks for</strong></dt><dd />
          {rows.map(([f, label, fmt]) => (
            <div key={f} style={{ display: 'contents' }}>
              <dt>{label}</dt><dd>{fmt(c.requested[f])}{over[f] && <strong className="warn"> · Over the limit</strong>}</dd>
            </div>
          ))}
        </dl>
        <dl className="facts">
          <dt><strong>Most per lab</strong></dt><dd />
          {rows.map(([f, label, fmt]) => <div key={f} style={{ display: 'contents' }}><dt>{label}</dt><dd>{fmt(c.ceiling[f])}</dd></div>)}
        </dl>
      </div>
      {c.over_ceiling && <p className="warn">{where}this lab asks for more than the limit, so it would be refused.</p>}
      {!c.over_ceiling && c.above_default && <p className="warn">{lobby ? "On Crucible's cluster this lab waits for an approver." : 'Bigger than a default lab: it needs an approver.'}</p>}
      {!c.fits && <p className="warn" role="status">Doesn&apos;t fit right now.</p>}
      {k && (
        <dl className="facts">
          <Meter label="Reserved by labs" used={k.labs} total={k.allocatable} />
          <Meter label="Reserved by Crucible" used={k.crucible} total={k.allocatable} />
          <Meter label="Reserved by the system" used={k.system} total={k.allocatable} />
          <Meter label="Free" used={k.free} total={k.allocatable} />
          <dt>Hosted labs</dt><dd>{k.hosted_running} of {k.hosted_max} hosted labs running</dd>
        </dl>
      )}
    </section>
  )
}
