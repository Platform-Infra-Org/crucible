import { memo, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api } from '../api'
import type { Outline } from '../types'
import { nextStep } from '../lib/next'
import { useFetch } from '../useFetch'
import { ErrorBox } from '../components/ErrorBox'
import { Loader } from '../components/Loader'
import { Markdown } from '../components/Markdown'
import { MoltenBar } from '../components/MoltenBar'

// Owns the scroll state so scrolling re-renders only this bar, never the parsed Markdown.
function ReadingProgress() {
  const [depth, setDepth] = useState(0)
  useEffect(() => {
    const on = () => {
      const el = document.documentElement
      const max = el.scrollHeight - el.clientHeight
      setDepth(max <= 0 ? 100 : Math.min(100, Math.round((el.scrollTop / max) * 100)))
    }
    on()
    window.addEventListener('scroll', on, { passive: true })
    return () => window.removeEventListener('scroll', on)
  }, [])
  return <div className="reading-progress"><MoltenBar percent={depth} label="Reading progress" caption={`${depth}% read`} /></div>
}

const ReadingBody = memo(Markdown)

export function ReadingPage() {
  const { team, training, module, item } = useParams()
  const nav = useNavigate()
  const path = `/api/programs/${team}/${training}/modules/${module}/reading/${item}`
  const { data, error } = useFetch<{ title: string; markdown: string }>(path)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string>()
  if (error) return <ErrorBox error={error} back={{ to: `/p/${team}/${training}`, label: 'Back to the training' }} />
  if (!data) return <Loader label="Unrolling the scroll…" />
  const markRead = async () => {
    setBusy(true)
    setErr(undefined)
    try {
      await api(`${path}/read`, { method: 'POST' })
      const home = `/p/${team}/${training}`
      const o = await api<Outline>(`/api/programs/${team}/${training}`).catch(() => undefined)
      nav((o && nextStep(o, `${home}/m`, { module: module!, kind: 'reading', id: item! })?.path) || home)
    } catch (e) {
      setErr((e as Error).message)
      setBusy(false)
    }
  }
  return (
    <article className="page">
      <ReadingProgress />
      <Link className="action back" to={`/p/${team}/${training}`}>Back to the training</Link>
      <ReadingBody text={data.markdown} assetBase={`/api/programs/${team}/${training}/assets`} />
      {err && <p className="error" role="alert">{err}</p>}
      <button className="primary" disabled={busy} onClick={markRead}>Mark as read and continue</button>
    </article>
  )
}
