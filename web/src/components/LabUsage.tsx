import type { LabUsage as Usage } from '../types'
import { fmtCPUQty, fmtMemQty, kindWords, liveWords, pct, quantity } from '../lib/resources'

/** A meter's number: an unreadable quantity counts as 0 rather than NaN. */
const amount = (s: string) => {
  const n = quantity(s)
  return Number.isFinite(n) ? n : 0
}

/**
 * LabUsage: what a ready hosted lab uses of Crucible's cluster: claimed of reserved, live use in words, its share.
 * The live sentence is plain text, not a live region: it changes on every poll, and nothing the user did changed it.
 */
export function LabUsage({ usage: u }: { usage: Usage }) {
  const cpu = `${fmtCPUQty(u.requested.cpu)} of ${fmtCPUQty(u.reserved.cpu)} reserved`
  const mem = `${fmtMemQty(u.requested.memory)} of ${fmtMemQty(u.reserved.memory)} reserved`
  return (
    <section className="panel resources" aria-label="What this lab uses">
      <h5>What this lab uses</h5>
      <p>{kindWords(u.isolation)} lab. {liveWords(u.live)}</p>
      <dl className="facts room">
        <dt>CPU</dt>
        <dd><span className="room-pair"><meter aria-label="CPU asked for, of what is reserved" aria-valuetext={cpu} min={0} max={amount(u.reserved.cpu)} value={amount(u.requested.cpu)} /> {cpu}</span></dd>
        <dt>Memory</dt>
        <dd><span className="room-pair"><meter aria-label="Memory asked for, of what is reserved" aria-valuetext={mem} min={0} max={amount(u.reserved.memory)} value={amount(u.requested.memory)} /> {mem}</span></dd>
        <dt>Pods</dt><dd>{u.requested.pods} of {u.reserved.pods}</dd>
        <dt>Storage</dt><dd>{fmtMemQty(u.requested.storage)} of {fmtMemQty(u.reserved.storage)}</dd>
      </dl>
      <p className="muted">Reserved: {pct(u.share.cpu_percent)} of Crucible&apos;s cluster CPU and {pct(u.share.memory_percent)} of its memory.</p>
    </section>
  )
}
