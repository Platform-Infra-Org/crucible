import { useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { Link, useParams } from 'react-router'
import { motion } from 'motion/react'
import { api, upload } from '../api'
import { useFetch } from '../useFetch'
import type { CheckResult, EstimateBreakdown, HintResult, LabView, ModuleLab, TaskDetail } from '../types'
import { usd, usdRate } from '../lib/money'
import { tierLabel } from './Approvals'
import { clockOffset } from '../lib/timer'
import { askNotifications, notificationsUndecided, toast } from '../lib/alerts'
import { advanceFocus } from '../lib/advanceFocus'
import { ResourcesPanel } from '../components/ResourcesPanel'
import { ClusterPick } from '../components/ClusterPick'
import { LabUsage } from '../components/LabUsage'
import { ReleaseHealth } from '../components/ReleaseHealth'
import { HOSTED_CONTEXT, clusterReady, hostedGate, keepAsking, keepPick, rememberContext, rememberedContext, showSize } from '../lib/cluster'
import { Embers } from '../components/Embers'
import { FeedbackBox } from '../components/Feedback'
import { ErrorBox } from '../components/ErrorBox'
import { IdleModal } from '../components/IdleModal'
import { Loader } from '../components/Loader'
import { Markdown } from '../components/Markdown'
import { SparkBurst } from '../components/SparkBurst'
import { Terminal } from '../components/Terminal'
import { openLabWeb } from '../lib/labWeb'
import { closeTab, initialTabs, openTab } from '../lib/terminals'
import { Timer } from '../components/Timer'

const endMessages: Record<string, string> = {
  ttl: 'Time ran out on this lab.',
  user: 'You ended the lab.',
  provision_timeout: 'The lab took too long to start.',
  schedule: "The training's schedule window closed.",
  kill_switch: 'An admin paused all labs.',
  agent_restarted: 'Your laptop agent restarted — start the lab again.',
  budget: 'The budget cap was reached.',
  bedtime: 'Crucible went to sleep before your lab was ready. Start it again in the morning.',
  workspace_full: 'Your workspace grew past 20 GiB, so the lab was put out.',
}

export function endMessage(lab: LabView): string {
  if (lab.end_reason === 'idle') return `Your lab was closed after ${Math.round(lab.idle_timeout_s / 60)} minutes of inactivity.`
  if (lab.end_reason === 'bedtime' && lab.cluster_context === HOSTED_CONTEXT) {
    return "Crucible's cluster stops for the night, which ends the labs on it. Start it again in the morning."
  }
  return endMessages[lab.end_reason ?? ''] ?? 'This lab has ended.'
}

// quenching: what a cluster lab being removed says, by where it ran.
export function quenching(lab: LabView): string {
  return lab.cluster_context === HOSTED_CONTEXT
    ? "Quenching: removing the lab from Crucible's cluster…"
    : 'Quenching: removing the lab from your cluster…'
}

// An aws lab's estimate, resource by resource: what the plan creates and what each costs an hour at AWS list prices.
function EstimateLines({ b }: { b: EstimateBreakdown }) {
  return (
    <details className="lab-settings cost-breakdown">
      <summary>How this estimate was worked out</summary>
      <p className="muted">
        What the lab's Terraform plan creates, priced per hour from AWS list prices or the lab's own declared price. The
        estimate is the total per hour times the lab's full time.
      </p>
      <div className="table-wrap"><table className="grid">
        <thead><tr><th>Resource</th><th>Type</th><th>Per hour</th><th>Usage per hour</th><th>Note</th></tr></thead>
        <tbody>
          {b.lines.map((l) => (
            <tr key={l.address}>
              <td><code>{l.address}</code></td><td>{l.type}</td><td>{usdRate(l.hourly_usd)}</td>
              <td>{l.usage_hourly_usd > 0 ? usdRate(l.usage_hourly_usd) : '—'}</td><td>{l.note ?? ''}</td>
            </tr>
          ))}
        </tbody>
        <tfoot><tr><th scope="row">Total per hour</th><td /><td>{usdRate(b.hourly_usd)}</td><td colSpan={2} /></tr></tfoot>
      </table></div>
    </details>
  )
}

function firstOpen(lab: LabView): string {
  return (lab.tasks.find((t) => t.status === 'open' || t.status === 'setup_failed') ?? lab.tasks[lab.tasks.length - 1]).id
}

// CapNote says why a waiting request needs an admin: the account's monthly limit, or a team's budget cap.
export function CapNote({ lab }: { lab: LabView }) {
  if (!lab.over_cap) return null
  return <p className="warn">{lab.cap_reason === 'account' ? "Waiting for an admin: the forge's monthly spend limit is reached."
    : 'This would pass a budget cap, so only an admin can approve it.'}</p>
}

export function LabPage() {
  const { team, training, module } = useParams()
  const modPath = `/api/programs/${team}/${training}/modules/${module}/lab`
  const [lab, setLab] = useState<LabView | null>(null)
  // Re-ask while the runtime is not ready, so starting the agent enables "Ignite" without a reload.
  const [poll, setPoll] = useState<number>()
  const { data: info, error } = useFetch<ModuleLab>(modPath, poll)
  const [starting, setStarting] = useState(false)
  const [startErr, setStartErr] = useState<string>()
  const [kubeContext, setKubeContext] = useState('')
  const [consent, setConsent] = useState(false)
  useEffect(() => {
    if (!info) return
    // The info refetches while waiting on the agent: keep the pick unless the agent stopped reporting it.
    setKubeContext((k) => keepPick(info.contexts ?? [], k, rememberedContext()))
    setLab(info.lab)
  }, [info])
  useEffect(() => {
    if (info) setPoll(keepAsking(info, kubeContext) ? 3000 : undefined)
  }, [info, kubeContext])
  useEffect(() => {
    if (!lab || ['destroyed', 'failed', 'rejected', 'expired'].includes(lab.state)) return
    const id = setInterval(async () => {
      try {
        setLab(await api<LabView>(`/api/labs/${lab.id}`))
      } catch { /* transient; next poll retries */ }
    }, lab.state === 'provisioning' || lab.state === 'waking' ? 2000 : 5000)
    return () => clearInterval(id)
  }, [lab?.id, lab?.state])

  const back = `/p/${team}/${training}`
  if (error) return <ErrorBox error={error} back={{ to: back, label: 'Back to the training' }} />
  if (!info) return <Loader label="Opening the workshop…" />
  if (lab?.state === 'provisioning') return <Loader label="Heating the crucible: provisioning your lab…" lines={lab.log} />
  if (lab?.state === 'destroying' && lab.runtime === 'aws') return <Loader label="Quenching: terraform is tearing down your cloud resources…" />
  if (lab?.state === 'destroying' && lab.runtime === 'cluster') return <Loader label={quenching(lab)} />
  if (lab?.state === 'waking') return <WakingLab lab={lab} setLab={setLab} />
  if (lab?.state === 'asleep') return <AsleepLab lab={lab} setLab={setLab} title={info.title} back={back} />
  if (lab && (lab.state === 'ready' || lab.state === 'destroying')) return <LabWorkspace lab={lab} setLab={setLab} title={info.title} back={back} />

  const cluster = info.runtime === 'cluster'
  const gate = cluster ? hostedGate(info.contexts ?? [], kubeContext, info.capacity) : ''
  const canStart = !cluster || (clusterReady(info.contexts ?? [], kubeContext, !!info.cluster_wide, consent) && gate !== 'too-big')
  const start = async () => {
    setStarting(true)
    setStartErr(undefined)
    try {
      if (cluster) rememberContext(kubeContext)
      setLab(await api<LabView>(modPath, { method: 'POST', json: cluster ? { context: kubeContext } : {} }))
    } catch (e) {
      setStartErr((e as Error).message)
    } finally {
      setStarting(false)
    }
  }
  const withdraw = async () => {
    if (!lab) return
    try {
      setLab(await api<LabView>(`/api/labs/${lab.id}`, { method: 'DELETE' }))
    } catch (e) {
      setStartErr((e as Error).message)
    }
  }
  const pending = lab?.state === 'pending_approval'
  const cooled = lab?.state === 'destroyed'
  return (
    <section className="page lobby">
      <Embers />
      <Link className="action back" to={back}>Back to the training</Link>
      <h1>{info.title}</h1>
      {cooled && lab && (
        <div className="cooled" role="status">
          <h2>The forge has cooled</h2>
          <p>{endMessage(lab)} Your progress is saved; passed tasks stay passed.</p>
          <p>
            Score {lab.score} / {lab.max_score} · {lab.tasks.filter((t) => t.status === 'passed').length} of {lab.tasks.length} tasks passed · hints used{' '}
            {lab.tasks.reduce((n, t) => n + t.hints_revealed, 0)}
          </p>
          {lab.lab_review && <FeedbackBox f={lab.lab_review} />}
          {lab.tasks.filter((t) => t.review).map((t) => (
            <div key={t.id}><h3>{t.title}</h3><FeedbackBox f={t.review!} /></div>
          ))}
        </div>
      )}
      {lab?.state === 'failed' && <p className="error" role="alert">The lab failed to start: {lab.error}</p>}
      {pending && lab && (
        <div className="request" role="status" data-testid="request-status">
          <p>
            Waiting for approval from {tierLabel[lab.tier]} · estimated {usd(lab.estimate_usd)}
            {lab.escalate_at && <> · moves up a tier at {new Date(lab.escalate_at).toLocaleString()}</>}
          </p>
          <CapNote lab={lab} />
          <button className="ghost" onClick={withdraw}>Withdraw request</button>
        </div>
      )}
      {lab?.state === 'rejected' && (
        <p className="error" data-testid="request-status">
          Your request was rejected by {lab.decided_by}{lab.decision_note ? `: “${lab.decision_note}”` : '.'}
        </p>
      )}
      {lab?.state === 'expired' && (
        <p className="muted" data-testid="request-status">
          {lab.end_reason === 'withdrawn' ? 'You withdrew your request.' : 'Nobody answered your request in time.'}
        </p>
      )}
      {!info.runtime_ready && (
        <p className="warn">
          {info.runtime_message} {(info.runtime === 'local' || info.runtime === 'cluster') && <Link className="action" to="/connect">Connect your laptop</Link>}
        </p>
      )}
      {info.blocked && <p className="warn">{info.blocked}</p>}
      {startErr && <p className="error" role="alert">{startErr}</p>}
      {!pending && cluster && <ClusterPick contexts={info.contexts ?? []} value={kubeContext} onChange={setKubeContext} clusterWide={!!info.cluster_wide} consent={consent} onConsent={setConsent} />}
      {!pending && info.capacity && showSize(info.contexts ?? [], kubeContext) && <ResourcesPanel capacity={info.capacity} lobby />}
      {!pending && (
        <button className="primary big" disabled={!info.runtime_ready || !!info.blocked || starting || !canStart} onClick={start}>
          {info.needs_approval ? `Request approval (${usd(info.estimate_usd)})` : gate === 'approval' ? 'Request approval' : cooled ? 'Ignite again' : 'Ignite the forge'}
        </button>
      )}
      {info.estimate_breakdown && <EstimateLines b={info.estimate_breakdown} />}
    </section>
  )
}

const sleptLine: Record<string, string> = {
  hibernated: 'Crucible hibernated your machines last night: they resume where you left them.',
  stopped: 'Crucible stopped your machines last night: they restart from their disks.',
}

// A lab that slept with the platform: how it slept, its deadline, and the one way back (spec 2026-11-05 §7).
export function AsleepLab({ lab, setLab, title, back }: { lab: LabView; setLab: (l: LabView) => void; title: string; back: string }) {
  const [err, setErr] = useState<string>()
  const [busy, setBusy] = useState(false)
  const act = async (method: 'POST' | 'DELETE') => {
    setBusy(true)
    setErr(undefined)
    try {
      setLab(await api<LabView>(method === 'POST' ? `/api/labs/${lab.id}/wake` : `/api/labs/${lab.id}`, { method, json: method === 'POST' ? {} : undefined }))
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const extend = async () => { // as the workspace's Timer does: a sleeping lab's time runs too
    try {
      const v = await api<LabView>(`/api/labs/${lab.id}/extend`, { method: 'POST' })
      setLab(v)
      if (v.extension_pending) toast('This extension needs an approval; your lab stays asleep meanwhile.')
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  return (
    <section className="page lobby">
      <Link className="action back" to={back}>Back to the training</Link>
      <h1>{title}</h1>
      <section className="panel asleep" aria-labelledby="asleep-h">
        <h2 id="asleep-h">Your lab is asleep</h2>
        <p>{sleptLine[lab.slept_as ?? 'stopped']}</p>
        {lab.ends_at && <p className="muted">It ends at {new Date(lab.ends_at).toLocaleString()}; its time runs while it sleeps.</p>}
        {lab.error && <p className="error" role="alert">{lab.error}</p>}
        {err && <p className="error" role="alert">{err}</p>}
        {lab.extension_pending && <p><span className="badge warn" role="status">Extension pending</span></p>}
        <div className="row">
          <button className="primary" disabled={busy} onClick={() => act('POST')}>Wake it</button>
          {lab.can_extend && <button className="ghost" disabled={busy} onClick={extend}>Extend</button>}
          <button className="ghost" disabled={busy} onClick={() => act('DELETE')}>End lab</button>
        </div>
      </section>
    </section>
  )
}

// A lab waking up: the loader, why a wake is stuck when it is, and a way out (a wake that failed with its machines maybe
// running stays waking until the sweep puts it back to sleep).
export function WakingLab({ lab, setLab }: { lab: LabView; setLab: (l: LabView) => void }) {
  const [err, setErr] = useState<string>()
  const end = async () => {
    if (!confirm('End this lab? Your progress is kept.')) return
    try {
      setLab(await api<LabView>(`/api/labs/${lab.id}`, { method: 'DELETE' }))
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  return (
    <section className="page lobby">
      <Loader label="Stoking the coals: starting your machines…" />
      {lab.error && <p className="error" role="alert">{lab.error}</p>}
      {err && <p className="error" role="alert">{err}</p>}
      <button className="ghost" onClick={end}>End lab</button>
    </section>
  )
}

const wokeLine: Record<string, string> = {
  hibernated: 'Your machines resumed where you left them.',
  stopped: "Your machines restarted from their disks; anything you hadn't saved is gone.",
}

// Shown once per wake, remembered per browser.
function WakeBanner({ lab }: { lab: LabView }) {
  const key = `crucible.woke.${lab.id}`
  const [seen] = useState(() => { try { return localStorage.getItem(key) === lab.woke_at } catch { return false } })
  useEffect(() => { try { if (lab.woke_at) localStorage.setItem(key, lab.woke_at) } catch { /* private window */ } }, [key, lab.woke_at])
  if (!lab.woke_at || !lab.slept_as || seen) return null
  return <p className="request" role="status">{wokeLine[lab.slept_as]}</p>
}

export function LabWorkspace({ lab, setLab, title, back }: { lab: LabView; setLab: (l: LabView) => void; title: string; back: string }) {
  const [split, setSplit] = useState(40)
  const [collapsed, setCollapsed] = useState(false)
  const [fontSize, setFontSize] = useState(() => {
    try { return Math.min(20, Math.max(12, Number(localStorage.getItem('crucible-term-font')) || 14)) } catch { return 14 }
  })
  const bump = (d: number) => setFontSize((f) => {
    const n = Math.min(20, Math.max(12, f + d))
    try { localStorage.setItem('crucible-term-font', String(n)) } catch { /* ignore */ }
    return n
  })
  const [taskId, setTaskId] = useState(() => firstOpen(lab))
  const [active, setActive] = useState(lab.terminals[0].name)
  const [tabs, setTabs] = useState(() => initialTabs(lab.terminals.map((t) => t.name), lab.open_terminals ?? []))
  const [askAlerts, setAskAlerts] = useState(() => {
    try { return notificationsUndecided() && localStorage.getItem('crucible-alerts') !== 'no' } catch { return notificationsUndecided() }
  })
  const offset = useMemo(() => clockOffset(lab.server_now, Date.now()), [lab.server_now])
  const sizeOf = (name: string) => lab.terminals.find((t) => t.name === name)?.size // a second copy keeps its terminal's size

  const tabRefs = useRef<(HTMLButtonElement | null)[]>([])
  const onTabKey = (e: React.KeyboardEvent, i: number) => {
    const n = tabs.length
    const next = e.key === 'ArrowRight' ? (i + 1) % n : e.key === 'ArrowLeft' ? (i - 1 + n) % n : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1
    if (next < 0) return
    e.preventDefault()
    setActive(tabs[next].key)
    tabRefs.current[next]?.focus()
  }
  // Full screen (spec §8.3): the Fullscreen API where the browser allows it, else a fixed overlay. Esc exits; inside a
  // terminal Esc belongs to the shell (vim), so Ctrl+Alt+↑ or Ctrl+Shift+F6 leaves the terminal first.
  const termsRef = useRef<HTMLElement>(null)
  const [full, setFull] = useState(false)
  useEffect(() => {
    const sync = () => setFull(document.fullscreenElement === termsRef.current)
    document.addEventListener('fullscreenchange', sync)
    return () => document.removeEventListener('fullscreenchange', sync)
  }, [])
  const toggleFull = () => {
    if (document.fullscreenElement) return void document.exitFullscreen().catch(() => setFull(false))
    if (full) return setFull(false)
    const el = termsRef.current
    if (el?.requestFullscreen && document.fullscreenEnabled) el.requestFullscreen().catch(() => setFull(true))
    else setFull(true)
  }
  const pipRefs = useRef<(HTMLButtonElement | null)[]>([])
  const [moved, setMoved] = useState('')
  // The panel remounts per task, so the focused Check button disappears: land on the next pip and say so.
  const advance = (l: LabView) => {
    const next = firstOpen(l)
    const f = advanceFocus(l.tasks, taskId, next)
    setTaskId(next)
    if (!f) return
    setMoved(f.message)
    requestAnimationFrame(() => pipRefs.current[f.index]?.focus())
  }
  const leaveTerminal = () => tabRefs.current[tabs.findIndex((t) => t.key === active)]?.focus()

  const lastBeat = useRef(0)
  const beat = () => {
    if (Date.now() - lastBeat.current < 60_000) return
    lastBeat.current = Date.now()
    api(`/api/labs/${lab.id}/activity`, { method: 'POST' }).catch(() => {})
  }
  const end = async () => {
    if (!confirm('End this lab? Your progress is kept.')) return
    try {
      setLab(await api<LabView>(`/api/labs/${lab.id}`, { method: 'DELETE' }))
    } catch (e) {
      toast((e as Error).message)
    }
  }
  const openWeb = (name: string) => openLabWeb(lab.id, name, {
    post: (path) => api<{ url: string }>(path, { method: 'POST', json: {} }),
    open: () => window.open('', '_blank'),
    fail: toast,
  })
  const openConsole = async () => {
    const tab = window.open('', '_blank') // opened in the click, so the browser doesn't block it
    try {
      const v = await api<{ url: string }>(`/api/labs/${lab.id}/console`, { method: 'POST', json: {} })
      if (tab) { tab.opener = null; tab.location.href = v.url } else window.location.assign(v.url)
    } catch (e) {
      tab?.close()
      toast(e instanceof Error ? e.message : 'The AWS console could not be opened')
    }
  }
  const extend = async () => {
    try {
      const v = await api<LabView>(`/api/labs/${lab.id}/extend`, { method: 'POST' })
      setLab(v)
      if (v.extension_pending) toast('This extension needs an approval; your lab keeps running meanwhile.')
    } catch (e) {
      toast((e as Error).message)
    }
  }
  // Terminals open and close by hand: a serial console allows one connection at a time, so closing its terminal (which
  // ends the shell, and with it the ssh session) is how a trainee gets a stuck console back.
  const openTerminal = (name: string) => {
    const tab = openTab(tabs, name)
    setTabs((x) => [...x, tab])
    setActive(tab.key)
  }
  const closeTerminal = async () => {
    const tab = tabs.find((t) => t.key === active)
    if (!tab) return
    const after = closeTab(tabs, active)
    setTabs(after.tabs)
    setActive(after.active)
    try { // the shell, and whatever it holds (a machine's one serial console connection), ends with it
      await api(`/api/labs/${lab.id}/terminals/${encodeURIComponent(tab.name)}?tab=${encodeURIComponent(tab.key)}`, { method: 'DELETE' })
    } catch (e) {
      toast((e as Error).message)
    }
  }
  const startDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    const body = e.currentTarget.parentElement!
    e.currentTarget.setPointerCapture(e.pointerId)
    const move = (ev: PointerEvent) => {
      const r = body.getBoundingClientRect()
      setSplit(Math.min(70, Math.max(25, ((ev.clientX - r.left) / r.width) * 100)))
    }
    const up = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }

  return (
    <div className="lab">
      <header className="lab-head">
        <Link className="action back" to={back} aria-label="Back to the training"></Link>
        <h1>{title}</h1>
        <span className="badge">{lab.runtime === 'local' ? 'Your laptop' : lab.runtime}</span>
        {lab.cluster_context && <span className="muted small">on {lab.cluster_context}</span>}
        {lab.self_reported && <span className="badge warn" title="Checks run on your own machine">self-reported</span>}
        <span className="muted small" title="Scorers can read what your terminals printed">Terminal output is recorded and visible to scorers</span>
        <span className="spacer" />
        <button className="ghost" aria-expanded={!collapsed} onClick={() => setCollapsed((c) => !c)}>{collapsed ? 'Show tasks' : 'Hide tasks'}</button>
        <Timer lab={lab} offset={offset} onExtend={extend} />
        {lab.runtime === 'aws' && lab.state === 'ready' && (
          <button className="ghost" onClick={openConsole} title="Opens the AWS console for this lab's resources, in a new tab">AWS console</button>
        )}
        {lab.state === 'ready' && lab.web?.map((w) => (
          <button key={w.name} className="ghost" onClick={() => openWeb(w.name)} title={`Opens ${w.name} in a new tab. It works only for you.`}>Open {w.name}</button>
        ))}
        <button className="ghost" onClick={end}>End lab</button>
      </header>
      <div>
        <WakeBanner lab={lab} />
        {lab.workspace_warning && (
          <p className="warn" role="status">Your workspace holds more than 20 GiB: delete files you don't need, or the lab will be put out at the next check.</p>
        )}
        {lab.complete && !lab.lab_review && <div className="banner pass" role="status">✦ Lab forged: {lab.score} / {lab.max_score} points</div>}
        {lab.lab_review && <FeedbackBox f={lab.lab_review} />}
        {askAlerts && (
          <div className="banner">
            Get a heads-up when your lab is about to cool down, even from another tab.{' '}
            <button className="ghost" onClick={async () => { await askNotifications(); setAskAlerts(false) }}>Enable alerts</button>
            <button className="ghost" onClick={() => { try { localStorage.setItem('crucible-alerts', 'no') } catch { /* storage blocked */ } setAskAlerts(false) }}>No thanks</button>
          </div>
        )}
      </div>
      {/* Hidden tasks leave the grid altogether, so the terminals get the one column; the splitter hides with them. The
          terminals' column may shrink below the width a terminal last drew at (minmax 0), or they spill off the page */}
      <div className="lab-body" style={{ gridTemplateColumns: collapsed ? 'minmax(0, 1fr)' : `${split}% 6px minmax(0, 1fr)` }}>
        <aside className="tasks" hidden={collapsed} onPointerDown={beat} onKeyDown={beat} onScroll={beat}>
          {lab.usage && <LabUsage usage={lab.usage} />}
          {lab.health && <ReleaseHealth health={lab.health} />}
          <ol className="task-pips">
            {lab.tasks.map((t, i) => (
              <li key={t.id}>
                <button ref={(el) => { pipRefs.current[i] = el }} className={`pip ${t.status} ${t.id === taskId ? 'current' : ''}`} disabled={t.status === 'locked'} onClick={() => setTaskId(t.id)} aria-label={`Task ${i + 1}: ${t.title} (${t.status})`}>
                  {i + 1}
                </button>
              </li>
            ))}
          </ol>
          <TaskPanel key={taskId} lab={lab} taskId={taskId} onLab={setLab} onAdvance={advance} />
          <div className="sr-only" role="status" aria-live="polite">{moved}</div>
        </aside>
        <div
          className="splitter" hidden={collapsed} role="separator" aria-orientation="vertical" aria-label="Resize panels" aria-valuemin={25} aria-valuemax={70} aria-valuenow={Math.round(split)} tabIndex={0}
          onPointerDown={startDrag}
          onKeyDown={(e) => {
            if (e.key === 'ArrowLeft') setSplit((s) => Math.max(25, s - 2))
            if (e.key === 'ArrowRight') setSplit((s) => Math.min(70, s + 2))
          }}
        />
        <section
          className={`terms${full ? ' fullscreen' : ''}`} ref={termsRef}
          onKeyDown={(e) => { if (e.key === 'Escape' && full && !(e.target as HTMLElement).closest('.terminal')) toggleFull() }}
        >
          <div className="tabs" role="tablist" aria-label="Terminals">
            {tabs.map((t, i) => (
              <button
                key={t.key} role="tab" id={`term-tab-${i}`} aria-controls={`term-panel-${i}`} aria-selected={active === t.key} tabIndex={active === t.key ? 0 : -1}
                ref={(el) => { tabRefs.current[i] = el }} onKeyDown={(e) => onTabKey(e, i)} onClick={() => setActive(t.key)}
              >{t.key}</button>
            ))}
            <span className="spacer" />
            <span className="muted small" title="The terminal captures Tab. Ctrl+Alt+↑ is taken by some operating systems; Ctrl+Shift+F6 always works">Ctrl+Alt+↑ or Ctrl+Shift+F6 leaves the terminal</span>
            <button className="ghost" aria-label="Smaller text" onClick={() => bump(-1)}>A−</button>
            <button className="ghost" aria-label="Larger text" onClick={() => bump(1)}>A+</button>
            {lab.terminals.map((t) => (
              <button key={t.name} className="ghost" title={`Opens another ${t.name} terminal`} onClick={() => openTerminal(t.name)}>+ {t.name}</button>
            ))}
            <button
              className="ghost" disabled={tabs.length < 2} onClick={closeTerminal}
              title="Closes this terminal and ends what is running in it. A serial console frees its one connection this way."
            >Close {active}</button>
            <button className="ghost" aria-pressed={full} title="Esc exits full screen" onClick={toggleFull}>Full screen</button>
          </div>
          {tabs.map((t, i) => <Terminal key={t.key} labId={lab.id} name={t.name} size={sizeOf(t.name)} tabKey={t.key} idx={i} onLeave={leaveTerminal} active={active === t.key} live={lab.state === 'ready'} fontSize={fontSize} />)}
        </section>
      </div>
      <IdleModal lab={lab} offset={offset} onHere={async () => {
        try {
          setLab(await api<LabView>(`/api/labs/${lab.id}/activity`, { method: 'POST' }))
        } catch (e) {
          toast((e as Error).message)
        }
      }} />
    </div>
  )
}

function ReviewForm({ base, onLab, onAdvance }: { base: string; onLab: (l: LabView) => void; onAdvance: (l: LabView) => void }) {
  const [notes, setNotes] = useState('')
  const [files, setFiles] = useState<FileList | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string>()
  const send = async () => {
    const form = new FormData()
    form.set('answer', notes)
    for (const f of Array.from(files ?? [])) form.append('file', f)
    setBusy(true)
    setErr(undefined)
    try {
      const l = await upload<LabView>(`${base}/submit`, form)
      onLab(l)
      onAdvance(l)
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="review-form">
      <label>Notes for the scorer <textarea rows={4} maxLength={20000} value={notes} onChange={(e) => setNotes(e.target.value)} /></label>
      <label>Files for the scorer <input type="file" multiple onChange={(e) => setFiles(e.target.files)} /></label>
      <button className="primary" disabled={busy} onClick={send}>{busy ? 'Submitting…' : 'Submit for review'}</button>
      {err && <p className="error" role="alert">{err}</p>}
    </div>
  )
}

function TaskPanel({ lab, taskId, onLab, onAdvance }: { lab: LabView; taskId: string; onLab: (l: LabView) => void; onAdvance: (l: LabView) => void }) {
  const task = lab.tasks.find((t) => t.id === taskId)!
  const [detail, setDetail] = useState<TaskDetail>()
  const [err, setErr] = useState<string>()
  const [answer, setAnswer] = useState('')
  const [output, setOutput] = useState<{ ok: boolean; text: string }>()
  const [busy, setBusy] = useState(false)
  const [spark, setSpark] = useState(0)
  const [shake, setShake] = useState(0)
  const base = `/api/labs/${lab.id}/tasks/${taskId}`

  useEffect(() => {
    let live = true
    api<TaskDetail>(base)
      .then(async (d) => {
        if (!live) return
        setDetail(d)
        if (d.setup_error) onLab(await api<LabView>(`/api/labs/${lab.id}`))
      })
      .catch((e: Error) => live && setErr(e.message))
    return () => { live = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base])
  const adv = useRef<number>(0)
  useEffect(() => () => clearTimeout(adv.current), [])

  if (err) return <p className="error">{err}</p>
  if (!detail) return <Loader label={task.has_setup && task.status === 'open' ? 'Preparing scenario…' : 'Reading the runes…'} />

  const done = task.status === 'passed' || task.status === 'skipped'
  const check = async () => {
    setBusy(true)
    try {
      const r = await api<CheckResult>(`${base}/check`, { method: 'POST', json: { answer } })
      setOutput({ ok: r.passed, text: r.output || (r.passed ? 'Passed.' : 'Not yet.') })
      onLab(r.lab)
      if (r.passed) {
        setSpark((s) => s + 1)
        adv.current = window.setTimeout(() => onAdvance(r.lab), 1200)
      } else setShake((s) => s + 1)
    } catch (e) {
      setOutput({ ok: false, text: (e as Error).message })
    } finally {
      setBusy(false)
    }
  }
  const hint = async () => {
    const cost = task.next_hint_cost
    if (cost > 0 && !confirm(`This hint costs ${cost} point${cost === 1 ? '' : 's'}. Reveal it?`)) return
    try {
      const r = await api<HintResult>(`${base}/hint`, { method: 'POST' })
      setDetail((d) => d && { ...d, hints: [...(d.hints ?? []), r.text] })
      onLab(r.lab)
    } catch (e) {
      setOutput({ ok: false, text: (e as Error).message })
    }
  }
  const reset = async () => {
    try {
      const l = await api<LabView>(`${base}/reset`, { method: 'POST' })
      onLab(l)
      const failed = l.tasks.find((t) => t.id === taskId)?.status === 'setup_failed'
      setOutput({ ok: !failed, text: failed ? 'Scenario setup failed again.' : 'Scenario reset.' })
    } catch (e) {
      setOutput({ ok: false, text: (e as Error).message })
    }
  }
  const skip = async () => {
    try {
      const l = await api<LabView>(`${base}/skip`, { method: 'POST' })
      onLab(l)
      onAdvance(l)
    } catch (e) {
      setOutput({ ok: false, text: (e as Error).message })
    }
  }

  return (
    <motion.div key={shake} animate={shake ? { x: [0, -8, 8, -5, 5, 0] } : {}} transition={{ duration: 0.4 }}>
      <Markdown text={detail.instructions} />
      {detail.setup_error && <p className="warn">{detail.setup_error}</p>}
      {task.kind === 'quiz' && (
        <label className="quiz-input">
          {task.quiz_prompt}
          <input aria-label="Your answer" value={answer} disabled={done} onChange={(e) => setAnswer(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && !busy && check()} />
        </label>
      )}
      {(detail.hints ?? []).map((h, i) => (
        <div key={i} className="hint">
          <strong>Hint {i + 1}</strong>
          <Markdown text={h} />
        </div>
      ))}
      <div className="row">
        {task.kind !== 'review' && task.status === 'open' && (
          <button className="primary" disabled={busy} onClick={check}>{busy ? 'Checking…' : 'Check'}</button>
        )}
        {task.status === 'open' && task.hints_revealed < task.hints_total && (
          <button className="ghost" onClick={hint}>Hint {task.next_hint_cost > 0 ? `(−${task.next_hint_cost} pts)` : '(free)'}</button>
        )}
        {!done && task.has_setup && <button className="ghost" onClick={reset}>Reset scenario</button>}
        {task.status === 'setup_failed' && <button className="ghost" onClick={skip}>Skip task</button>}
        <SparkBurst trigger={spark} />
      </div>
      {task.kind === 'review' && task.status === 'open' && <ReviewForm base={base} onLab={onLab} onAdvance={onAdvance} />}
      {task.review && <FeedbackBox f={task.review} />}
      {task.status === 'passed' && <p className="pass">✦ Passed: {task.awarded} / {task.points} points</p>}
      {/* one persistent polite region: a node that mounts already filled is often not announced */}
      <div role="status" aria-live="polite">
        {output && <pre className={`check-output ${output.ok ? 'ok' : 'bad'}`}>{output.text}</pre>}
      </div>
    </motion.div>
  )
}
