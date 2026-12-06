import type { LabUsage as Usage } from '../types'
import { fmtCPUQty, fmtMemQty, kindWords, liveWords, pct, quantity } from '../lib/resources'

/** LabUsage: what a ready hosted lab uses of Crucible's cluster: claimed of reserved, live use in words, its share. */
export function LabUsage({ usage: u }: { usage: Usage }) {
  const cpuMax = quantity(u.reserved.cpu), memMax = quantity(u.reserved.memory)
  return (
    <section className="panel resources" aria-label="What this lab uses">
      <h5>What this lab uses</h5>
      <div role="status">
        <p>{kindWords(u.isolation)} lab. {liveWords(u.live)}</p>
      </div>
      <dl className="facts room">
        <dt>CPU</dt>
        <dd><span className="room-pair"><meter aria-label="CPU asked for, of what is reserved" min={0} max={cpuMax} value={quantity(u.requested.cpu)} /> {fmtCPUQty(u.requested.cpu)} of {fmtCPUQty(u.reserved.cpu)} reserved</span></dd>
        <dt>Memory</dt>
        <dd><span className="room-pair"><meter aria-label="Memory asked for, of what is reserved" min={0} max={memMax} value={quantity(u.requested.memory)} /> {fmtMemQty(u.requested.memory)} of {fmtMemQty(u.reserved.memory)} reserved</span></dd>
        <dt>Pods</dt><dd>{u.requested.pods} of {u.reserved.pods}</dd>
        <dt>Storage</dt><dd>{fmtMemQty(u.requested.storage)} of {fmtMemQty(u.reserved.storage)}</dd>
      </dl>
      <p className="muted">Reserved: {pct(u.share.cpu_percent)} of Crucible&apos;s cluster CPU and {pct(u.share.memory_percent)} of its memory.</p>
    </section>
  )
}
