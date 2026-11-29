import { Link, useParams } from 'react-router'
import { useFetch } from '../useFetch'
import type { Forge, Outline } from '../types'
import { ErrorBox } from '../components/ErrorBox'
import { Loader } from '../components/Loader'
import { MoltenBar } from '../components/MoltenBar'
import { itemPath, nextStep, stepLabel } from '../lib/next'

const statusLabel = { new: 'Not started', in_progress: 'In progress', pending_review: 'Waiting for a scorer', complete: 'Done' } as const

export function TrainingPage() {
  const { team, training } = useParams()
  const { data, error } = useFetch<Outline>(`/api/programs/${team}/${training}`)
  const forge = useFetch<Forge>('/api/me/forge') // an error shows nothing
  if (error) return <ErrorBox error={error} />
  if (!data) return <Loader label="Unrolling the blueprint…" />
  const sword = forge.data?.swords.find((w) => w.training === training)
  const base = `/p/${team}/${training}/m`
  const step = nextStep(data, base)
  return (
    <section className="page">
      <Link className="action back" to="/">Hearth</Link>
      <h1>{data.title}</h1>
      <p className="lede">{data.description}</p>
      {sword && <p className="sword-line">Your sword: <strong>{sword.rank}</strong> · {sword.percent}% · {sword.next ? `next ${sword.next.name} at ${sword.next.at}%` : 'finished'}</p>}
      <MoltenBar percent={data.percent} />
      {step ? (
        <p><Link className="button-link" to={step.path}>{data.percent > 0 ? 'Continue' : 'Start'}: {stepLabel(step)}</Link></p>
      ) : data.modules.every((m) => m.complete) ? (
        <p className="pass"><span aria-hidden="true">✦</span> You've finished this training.</p>
      ) : data.modules.some((m) => !m.locked && m.items.some((it) => it.status === 'pending_review')) ? (
        <p className="muted">The rest is waiting for a scorer.</p>
      ) : (
        <p className="muted">Raise your score in an open module to go on.</p>
      )}
      <ol className="modules">
        {data.modules.map((m) => (
          <li key={m.id} className={`module ${m.locked ? 'locked' : ''} ${m.complete ? 'complete' : ''}`} data-testid={`module-${m.id}`} data-locked={m.locked}>
            <h2>
              <span aria-hidden="true">{m.locked ? '🔒' : m.complete ? '✦' : '◆'}</span> {m.title}
            </h2>
            {m.locked && data.progression === 'linear' && <p className="muted">Finish the modules above to open this one.</p>}
            <ul>
              {m.items.map((it) => (
                <li key={it.kind + it.id} className="item">
                  {m.locked ? (
                    <span className="muted">{it.kind === 'reading' ? it.title : it.kind === 'quiz' ? 'Quiz' : 'Lab'}</span>
                  ) : (
                    <Link to={itemPath(base, m.id, it)}>{it.kind === 'reading' ? it.title : it.kind === 'quiz' ? 'Quiz' : 'Lab'}</Link>
                  )}
                  <span className={`badge ${it.status}`}>{statusLabel[it.status]}</span>
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
    </section>
  )
}
