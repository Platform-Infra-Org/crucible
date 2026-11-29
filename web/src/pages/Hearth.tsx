import { useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useMe } from '../me'
import { useFetch } from '../useFetch'
import type { Forge, Outline, ProgramCard, Sword } from '../types'
import { randomQuote } from '../lib/quotes'
import { nextBanner } from '../lib/forge'
import { nextStep, stepLabel } from '../lib/next'
import { Embers } from '../components/Embers'
import { Loader } from '../components/Loader'
import { MoltenBar } from '../components/MoltenBar'
import { CraftCard, RankUp, RankUpSlot } from '../components/RankCard'

function TrainingCard({ c, sword }: { c: ProgramCard; sword?: Sword }) {
  // ponytail: one outline request per card; add a `next` field to /api/programs if people take many trainings
  const outline = useFetch<Outline>(c.available ? `/api/programs/${c.team}/${c.training}` : null)
  const o = outline.data
  const step = o && nextStep(o, `/p/${c.team}/${c.training}/m`)
  return (
    <article className="card card-link">
      <h2><Link to={`/p/${c.team}/${c.training}`}>{c.title}</Link></h2>
      <p className="muted">{c.team_name}{sword && <> · sword: <strong>{sword.rank}</strong></>}</p>
      <p>{c.description}</p>
      <MoltenBar percent={c.percent} />
      {!c.available && <p className="warn">Content unavailable right now</p>}
      {step && <p><Link className="action" to={step.path}>{c.percent > 0 ? 'Continue' : 'Start'}: {stepLabel(step)}</Link></p>}
      {!step && o && o.modules.length > 0 && o.modules.every((m) => m.complete) && <p className="muted">Finished.</p>}
    </article>
  )
}

export function Hearth() {
  const { me } = useMe()
  const { data, error } = useFetch<ProgramCard[]>('/api/programs')
  const forge = useFetch<Forge>('/api/me/forge') // an error shows nothing; the cards still render
  const [done, setDone] = useState<string[]>([]) // banners dismissed this visit
  const h1 = useRef<HTMLHeadingElement>(null)
  const quote = useMemo(randomQuote, [])
  const first = (me.user.name || me.user.email).split(/[ @]/)[0]
  // One banner at a time: the smith rise first, then each sword's, in order; dismissing shows the next.
  const b = nextBanner(forge.data?.rank_up, new Set(done))
  const banner = b && (
    <RankUp key={b.key} kind={b.kind} training={b.trainingId ? { id: b.trainingId, title: b.trainingTitle ?? '' } : undefined} title={b.title} level={b.level}
      onDone={() => { setDone((d) => [...d, b.key]); h1.current?.focus() }} />
  )
  return (
    <section className="page">
      <Embers count={12} />
      <h1 ref={h1} tabIndex={-1}>Hearth</h1>
      <RankUpSlot>
        {banner}
      </RankUpSlot>
      <p className="lede">
        Welcome back, {first}. <em>“{quote}”</em>
      </p>
      {error && <p className="error">{error.message}</p>}
      {!data && !error && <Loader label="Gathering your trainings…" />}
      {data && data.length === 0 && <p className="muted empty"><span>You're not taking any training yet. The people who run a training make you a participant; <Link to="/trainings">see what trainings there are</Link>.</span></p>}
      {data && data.length > 0 && (
        <div className="cards">
          {data.map((c) => (
            <TrainingCard key={c.team + c.training} c={c} sword={forge.data?.swords.find((w) => w.training === c.training)} />
          ))}
        </div>
      )}
      <div className="forge-slot">{forge.data && <CraftCard forge={forge.data} />}</div>
    </section>
  )
}
