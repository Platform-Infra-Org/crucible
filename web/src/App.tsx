import { lazy, Suspense, useEffect, useState } from 'react'
import { Link, Route, Routes } from 'react-router'
import { MotionConfig } from 'motion/react'
import { api, whoAmI } from './api'
import { CalmContext, MeContext, osCalm, useMe } from './me'
import type { Me } from './types'
import { applyTheme, lastLook, rememberLook } from './theme/theme'
import { addQuotes } from './lib/quotes'
import { Loader } from './components/Loader'
import { ForgeGate } from './components/ForgeGate'
import { PerPath } from './components/PerPath'
import { Nav } from './components/Nav'
import { Toaster } from './components/Toaster'
import { Hearth } from './pages/Hearth'
import { TrainingPage } from './pages/Training'
import { ReadingPage } from './pages/Reading'
import { QuizPage } from './pages/Quiz'
import { LabPage } from './pages/Lab'
import { ConnectPage } from './pages/Connect'
import { SettingsPage } from './pages/Settings'
import { TeamPage, TeamsIndex } from './pages/Team'
import { ApprovalsPage } from './pages/Approvals'
import { LedgerPage } from './pages/Ledger'
import { AnvilDetailPage, AnvilPage } from './pages/Anvil'
import { ForgeStatusPage } from './pages/ForgeStatus'
import { AdminSettingsPage } from './pages/AdminSettings'
import { AdminReposPage } from './pages/AdminRepos'
import { JourneyPage } from './pages/Journey'
import { TrainingsPage } from './pages/Trainings'
import { ManageTrainingsPage } from './pages/ManageTrainings'
import { LabsPage } from './pages/Labs'
import { EditsPage } from './pages/Edits'
import { NewDraftPage } from './pages/NewDraft'
import { EditReviewPage } from './pages/EditReview'
import { DocsPage } from './pages/Docs'

export { useMe }

const Ide = lazy(() => import('./pages/editor/Ide')) // Monaco stays out of the main bundle (scripts/check-chunks.mjs)

export default function App() {
  const [me, setMe] = useState<Me>()
  const [error, setError] = useState<string>()
  const [signedOut, setSignedOut] = useState(false)
  useEffect(() => {
    const meta = api<{ quotes: string[]; default_theme?: string }>('/api/meta')
    meta.then((m) => addQuotes(m.quotes ?? [])).catch(() => {})
    whoAmI()
      .then((m) => {
        if (!m) { // nobody signed in: the gate, in the look last used in this browser, else the forge's default theme
          setSignedOut(true)
          const last = lastLook()
          if (last) applyTheme(last.theme, last.calm)
          else meta.then((x) => applyTheme(x.default_theme || 'forge', false)).catch(() => {})
          return
        }
        setMe(m)
        applyTheme(m.user.theme || m.default_theme, m.user.calm_motion)
        rememberLook(m.user.theme || m.default_theme, m.user.calm_motion)
      })
      .catch((e: Error) => setError(e.message))
  }, [])

  const calm = (me ? me.user.calm_motion : !!lastLook()?.calm) || osCalm()
  const wrap = (children: React.ReactNode) => (
    <CalmContext.Provider value={calm}>
      <MotionConfig reducedMotion={calm ? 'always' : 'never'} transition={calm ? { duration: 0 } : undefined}>
        {children}
      </MotionConfig>
    </CalmContext.Provider>
  )

  if (error) return wrap(<div className="center"><p className="error">{error}</p></div>)
  if (signedOut) return wrap(<ForgeGate calm={calm} />)
  if (!me) return wrap(<Loader label="Stoking the forge…" />)

  const setPrefs = async (theme: string, calm: boolean) => {
    await api('/api/me/prefs', { method: 'PUT', json: { theme, calm_motion: calm } })
    setMe({ ...me, user: { ...me.user, theme, calm_motion: calm } })
    applyTheme(theme, calm)
    rememberLook(theme, calm)
  }
  const setAvatar = async (avatar: string) => {
    await api('/api/me/avatar', { method: 'PUT', json: { avatar } })
    setMe({ ...me, user: { ...me.user, avatar } })
  }
  return wrap(
    <MeContext.Provider value={{ me, setPrefs, setAvatar }}>
        <Nav />
        <Routes>
          <Route path="/" element={<Hearth />} />
          <Route path="/p/:team/:training" element={<TrainingPage />} />
          <Route path="/p/:team/:training/m/:module/read/:item" element={<PerPath><ReadingPage /></PerPath>} />
          <Route path="/p/:team/:training/m/:module/quiz" element={<PerPath><QuizPage /></PerPath>} />
          <Route path="/p/:team/:training/m/:module/lab" element={<PerPath><LabPage /></PerPath>} />
          <Route path="/trainings" element={<TrainingsPage />} />
          <Route path="/trainings/manage" element={<ManageTrainingsPage />} />
          <Route path="/trainings/manage/:training" element={<ManageTrainingsPage />} />
          <Route path="/labs" element={<LabsPage />} />
          <Route path="/connect" element={<ConnectPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="/teams" element={<TeamsIndex />} />
          <Route path="/teams/:team" element={<TeamPage />} />
          <Route path="/teams/:team/journey" element={<JourneyPage />} />
          <Route path="/approvals" element={<ApprovalsPage />} />
          <Route path="/ledger" element={<LedgerPage />} />
          <Route path="/anvil" element={<AnvilPage />} />
          <Route path="/anvil/:id" element={<AnvilDetailPage />} />
          <Route path="/edits" element={<EditsPage />} />
          <Route path="/edits/new" element={<NewDraftPage />} />
          <Route path="/edits/drafts/:id" element={<Suspense fallback={<Loader label="Heating the editor…" />}><Ide /></Suspense>} />
          <Route path="/edits/:id" element={<EditReviewPage />} />
          <Route path="/admin" element={<ForgeStatusPage />} />
          <Route path="/admin/settings" element={<AdminSettingsPage />} />
          <Route path="/admin/repos" element={<AdminReposPage />} />
          <Route path="/docs/*" element={<DocsPage />} />
          <Route path="*" element={<div className="center"><div><h1>Lost in the smoke</h1><Link to="/">Back to the Hearth</Link></div></div>} />
        </Routes>
        <Toaster />
    </MeContext.Provider>,
  )
}
