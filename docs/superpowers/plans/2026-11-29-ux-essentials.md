# UX essentials: the trainee's path through a training

A heuristic review of the SPA (`web/src`), read against Nielsen's heuristics and the Laws of UX, found that the
trainee's main loop (open a training, read, take the quiz, run the lab, come back tomorrow) makes people do work the
interface could do, and labels state in words they have to decode. This plan fixes the essential findings only.
Admin and scorer pages (Anvil, Ledger, Forge settings, Repositories, Manage trainings) were reviewed and left alone:
they are dense but consistent, and their users are few and experienced.

Spec: none beyond this plan and `.claude/skills/crucible-ui/SKILL.md` (the binding design rules).

## Findings this plan fixes

| # | Finding | Principle | Severity |
|---|---|---|---|
| F1 | A training page lists every item but has no "continue here"; a returning trainee scans every module for the first unfinished item | Recognition over recall (H6), Goal-gradient, excise | 3 |
| F2 | *Mark as read* drops the trainee back on the outline, so every reading costs a round trip to pick the next item | Navigational excise, Flexibility (H7) | 3 |
| F3 | Item statuses read *Cold / Heating / Awaiting the hammer / Forged*: the state a trainee acts on is in metaphor only | Match with the real world (H2), clarity over personality | 3 |
| F4 | Locked modules show a 🔒 and nothing else: no reason, no way to open them | Visibility of status (H1), Error recovery (H9) | 2 |
| F5 | A quiz can be submitted with unanswered questions, spending a limited attempt without warning | Error prevention (H5) | 3 |
| F6 | The quiz result renders below the human-scored questions, away from the Submit button; the heading *Prove your temper* does not say it is the quiz that was clicked | Visibility (H1), Proximity, Consistency (H4) | 2 |
| F7 | The Labs list shows raw states (`pending approval`, `destroyed`); its empty state does not say how a lab appears | H2, Blank-slate pattern | 2 |
| F8 | On Connect your laptop, *Generate pairing token* is the primary button even while the agent is connected, and generating silently disconnects it; *Copy command* gives no feedback | Error prevention (H5), Visibility (H1) | 3 |
| F9 | The main nav holds up to 10 links plus three menus and wraps to several rows on a phone; *Settings* duplicates the user card and *Connect your laptop* is a once-per-laptop task | Hick's law, Aesthetic and minimalist design (H8) | 2 |
| F10 | `ErrorBox` is a dead end: only *Back to the Hearth*, no retry after a transient failure | H9, User control (H3) | 2 |
| F11 | The Hearth's empty state does not point to the catalog; theme/motion saves fail silently | Blank-slate pattern, H1 | 1 |

## Global constraints

- Follow `.claude/skills/crucible-ui/SKILL.md` exactly: colours from tokens only, every theme, motion stops under calm,
  strict CSP (no inline scripts, dynamic style only through React's `style` prop), plain copy from the user's side.
- Logic goes in pure functions in `web/src/lib/` with a `*.test.ts` written first. Page changes get or extend a render
  test (`renderToStaticMarkup`, mocking `../useFetch` and `../me` as the existing `*.test.tsx` files do).
- Copy that changes must change everywhere it is asserted or documented: grep `web/src`, `e2e/tests` and `docs/user`
  for the old string and update them in the same commit. Do not run the e2e suite (the controller runs it once).
- A changed design pattern updates `.claude/skills/crucible-ui/SKILL.md` in the same commit.
- Checks before committing: `cd web && npm test && npx tsc -b && npm run lint && npm run build`, and
  `export PATH=$PWD/.local/tools/go/bin:$PWD/.local/tools:$PATH && go test ./internal/docs` from the repo root.
- Commit only your files, pathspec form: `git commit -m "…" -- <paths>`, ending with the trailer
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Conventional-commit titles (`feat(web): …`, `fix(web): …`).
- Never touch Docker, `~/.kube/config`, or AWS.

## Task 1: Continue where you left off, plain item statuses, why a module is locked (F1, F3, F4)

Files: create `web/src/lib/next.ts` and `web/src/lib/next.test.ts`; modify `web/src/pages/Training.tsx`; add
`web/src/pages/Training.test.tsx`.

`lib/next.ts`:

```ts
import type { ItemView, Outline } from '../types'
export type Step = { module: string; moduleTitle: string; item: ItemView; path: string }
// itemPath moves here from Training.tsx unchanged (base is `/p/<team>/<training>/m`).
export function itemPath(base: string, module: string, it: ItemView): string
// nextStep: the first item, in outline order, in a module that is not locked, whose status is 'new' or
// 'in_progress' (pending_review waits on a scorer, complete is done). With `after`, only items that come after that
// one in outline order count (never wraps back). `after` matches a reading by module + kind + id, and a quiz or lab
// by module + kind alone.
export function nextStep(o: Outline, base: string, after?: { module: string; kind: ItemView['kind']; id?: string }): Step | undefined
// stepLabel: a reading's title; otherwise 'Quiz: <module title>' or 'Lab: <module title>'.
export function stepLabel(s: Step): string
```

Tests cover: first unfinished item; skipping locked modules, complete and pending_review items; `after` a reading,
`after` a quiz (matched without id); nothing after the last item → `undefined`; a finished outline → `undefined`.

`Training.tsx`:
- Use `itemPath` from `lib/next.ts`.
- Plain status words: `new` → **Not started**, `in_progress` → **In progress**, `pending_review` → **Waiting for a
  scorer**, `complete` → **Done**. Keep the badge classes as they are.
- Under the `MoltenBar`, before the module list, a next-step line: when `nextStep(data, base)` gives a step, an
  `a.button-link` (a `Link`) reading `Continue: <stepLabel>` if `data.percent > 0`, else `Start: <stepLabel>`. When
  there is no step and every module is complete: `<p className="pass">✦ You've finished this training.</p>`. When
  there is no step otherwise (the rest waits on a scorer): `<p className="muted">The rest is waiting for a scorer.</p>`.
- In each locked module, when `data.progression === 'linear'`, under the `h2`:
  `<p className="muted">Finish the modules above to open this one.</p>`.
- Update `.claude/skills/crucible-ui/SKILL.md` with a row for the next-step pattern ("Next step": one `a.button-link`
  under the progress bar naming the next item, from `lib/next.ts`) and the plain status words.

## Task 2: Reading and quiz move you on; the quiz guards your attempts (F2, F5, F6)

Files: modify `web/src/pages/Reading.tsx`, `web/src/pages/Quiz.tsx`, `web/src/lib/quizResult.ts` (+ its test); add
render tests where useful. Uses `nextStep`, `stepLabel` from `web/src/lib/next.ts` (Task 1).

Reading:
- The button reads **Mark as read and continue**. After the POST succeeds, fetch the outline
  (`api<Outline>(`/api/programs/${team}/${training}`)`), and navigate to
  `nextStep(o, base, { module, kind: 'reading', id: item })?.path`; with no step, or if the outline fetch fails,
  navigate to the training page as today.

Quiz:
- `h1` is **Quiz**; the muted pass-mark line becomes `<p className="lede">Prove your temper. Pass mark: N%.</p>`.
- `lib/quizResult.ts`: `export function unanswered(questions: PublicQuestion[], answers: Record<string, unknown>): number`
  counts non-human questions with no answer: `single` undefined; `multi` undefined or empty; `exact`/`regex` empty
  after trim; `match` any pick of `-1`; `order` never counts. Test first.
- Before submitting, when `unanswered(...) > 0`, ask with `window.confirm`:
  `` `${n} ${n === 1 ? 'question has' : 'questions have'} no answer yet. Submit anyway?` `` and, when
  `attempts_left !== undefined`, append `` ` This uses one of your ${attempts_left} attempts left.` ``. Cancel aborts.
- Move the `role="status"` result element to directly after the Submit row (before the human-scored questions). It
  stays rendered (empty) so it remains a live region.
- On a passed, complete result, the result's link is `Continue: <stepLabel>` to
  `nextStep(o, base, { module, kind: 'quiz' })` from a fresh outline fetch, falling back to the existing
  *Back to the training* link when there is no step or the fetch fails. A failed result keeps *Back to the training*.

## Task 3: Labs in plain words, safer pairing (F7, F8)

Files: create `web/src/lib/labState.ts` (+ test); modify `web/src/pages/Labs.tsx`, `web/src/pages/Connect.tsx`,
`web/src/pages/Lab.tsx` (two lines).

- `lib/labState.ts`: `labStateWords: Record<LabState, string>`: pending_approval **Waiting for approval**,
  provisioning **Starting**, ready **Running**, destroying **Ending**, destroyed **Ended**, failed **Failed to start**,
  rejected **Rejected**, expired **Request expired**, asleep **Asleep**, waking **Waking**. And
  `labStateBadge(s: LabState): string`: `ready` → `in_progress`, `failed` → `failing`, `pending_approval` → `warn`,
  everything else → `''`. Test both (every `LabState` has words).
- `Labs.tsx`: the State cell is `<span className={`badge ${labStateBadge(l.state)}`}>{labStateWords[l.state]}</span>`.
  Empty state: `<p className="muted empty">No labs yet. Start one from a module of a training on your <Link to="/">Hearth</Link>; it shows here while it runs and after it ends.</p>`.
- `Connect.tsx`: when `status?.online`, the Generate button is `ghost` (not `primary`) and asks first with
  `window.confirm('Your agent is connected now. A new token disconnects it until you run the new command. Generate one anyway?')`;
  when offline it stays `primary` with no confirm. *Copy command* uses
  `navigator.clipboard.writeText(cmd.command).then(() => toast('Command copied.'), () => toast('Could not copy: select the command and copy it by hand.'))`
  (`toast` from `lib/alerts`).
- `Lab.tsx` lobby: the `startErr` paragraph and the `lab.state === 'failed'` paragraph get `role="alert"`.
- Add a render test for Labs (a row's words, the empty state).

## Task 4: A shorter nav, errors you can retry, the Hearth's blank slate (F9, F10, F11)

Files: modify `web/src/components/Nav.tsx`, `web/src/components/UserMenu.tsx`, `web/src/components/ErrorBox.tsx`,
`web/src/pages/Hearth.tsx`, `web/src/pages/Settings.tsx`; tests as needed.

- `Nav.tsx`: remove the *Connect your laptop* and *Settings* links. `UserMenu.tsx`: in `.user-card-foot`, beside the
  existing *Settings* link, add `<Link to="/connect" onClick={() => setOpen(false)}>Connect your laptop</Link>`.
  (The lab lobby already links to `/connect` when the agent is missing.) Update every e2e step and `docs/user` page
  that reaches Settings or Connect through the main nav to go through the user card instead.
- `ErrorBox.tsx`: unless `400 <= error.status < 500`, add `<button className="ghost" onClick={() => window.location.reload()}>Try again</button>`
  in a `.row` with the existing back link.
- `Hearth.tsx`: the no-trainings line becomes
  `<p className="muted empty">You're not taking any training yet. The people who run a training make you a participant; <Link to="/trainings">see what trainings there are</Link>.</p>`.
- `Settings.tsx`: theme and motion changes catch a failed `setPrefs` and show
  `` toast(`Your look was not saved: ${e.message}`) ``.
