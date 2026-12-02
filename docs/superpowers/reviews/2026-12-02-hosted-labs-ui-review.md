# Hosted cluster labs: design critique and UX pass (2026-12-02)

Plan Task 15. Scope: the *Run it on* picker with *Crucible's cluster · nothing to install* (`ClusterPick`), the size
panel (`ResourcesPanel`) in the lab lobby and on the approval card. Spec sections 5 and 9 of
`docs/superpowers/specs/2026-12-01-hosted-cluster-labs-design.md`.

**Method.** Heuristic evaluation (Nielsen H1–H10, severity 0–4) and UX-law check per the design-critique skill; two
task walk-throughs per the ux-research skill (the trainee: *can I start this lab, and if not, why and what do I do?*;
the approver: *can I decide in one look?*). Screens were rendered from server-shaped fixtures (quantities such as
`1500m`, `3Gi`, `50Gi`; cluster numbers in `cpu_milli`/`memory_bytes`) on the Vite dev server with Playwright route
mocks, in Forge, Anvil, Parchment and High Contrast, at 1440px and 390px. Scenarios: hosted only; hosted plus agent
contexts (one a long EKS ARN); a cluster-wide lab with a trainee's own cluster picked; a bigger-than-default hosted
lab; no room; over the per-lab limit; an approver in the lobby; the approval card with room and without.

No live users were tested; this is an expert review. The findings marked *test this* are where a usability round
would settle it.

## Findings

| # | Screen | Finding | Principle | Sev | Done |
|---|---|---|---|---|---|
| 1 | Lobby, over the limit | The panel said the lab *would be refused*, yet **Ignite the forge** stayed enabled; the trainee clicked into a refusal. It also said *Doesn't fit right now* underneath, a second warning for the same dead end. | H5 error prevention, H1 | 3 | Fixed: `hostedGate` disables the button for a hosted pick over the limit; a refusal is the only line. |
| 2 | Lobby, bigger than default | The panel said *waits for an approver* while the button read **Ignite the forge** (the lobby's quote has no pick, so `needs_approval` is false). Two signals disagree on what clicking does. | H4 consistency, H1 | 3 | Fixed: the button reads **Request approval** when Crucible's cluster is picked and the lab is above the default. |
| 3 | Lobby, no room | *Doesn't fit right now.* named no cause and no next step. | H9 recover from errors | 3 | Fixed: *Crucible's cluster has no room for it right now. Try again later, or pick a cluster of your own.* The button stays enabled (the room changes; the lobby doesn't poll it) and the server's refusal names the numbers. |
| 4 | Lobby, own cluster picked | With `kind-dev` picked the panel still said *Size on Crucible's cluster … waits for an approver*: a trainee could think their own-cluster lab needs approval. | H2, Selective attention | 3 | Fixed: `showSize` hides the panel once a cluster of the trainee's own is picked. |
| 5 | Panel, both places | *Asks for* and *Most per lab* were two separate lists repeating every label; on a phone they stacked one screen apart, so comparing 3 CPU with 4 CPU meant holding a number in memory. | Proximity, Working memory, H6 | 3 (phone) / 2 | Fixed: one table, a row per value, the two columns side by side. |
| 6 | Approval card / approver lobby, phone | The cluster room's `dl` gave the values a sliver of width: *4.5 / CPU / of / 8 …* one word per line, *hoste d labs runni ng*, meters off the panel edge. | Responsive, H8 | 3 | Fixed: at ≤640px the row label sits above its meters; the approval card's own facts stack the same way. |
| 7 | Room meters | Each row had two bare meters and one combined text; which bar was CPU and which memory was only in `aria-label`. | Never colour/shape alone, H6 | 2 | Fixed: each bar has a visible caption and its own *x of y* (`span.room-pair`), memory meters aligned down the rows. |
| 8 | Approver, decide in one look | To tell whether the lab fits the approver had to subtract *Free* from the ask in their head; the no-room line didn't say what approving would do. | Tesler's law, H1 | 2 | Fixed: *It reserves 3 CPU and 6 GiB; 2.3 CPU and 19.5 GiB are free now.*; no room reads *approved now, it fails to start; the trainee can start it again within an hour without asking*. |
| 9 | Lobby, fits | A default lab that fits got twelve numbers and no statement that all is well. | H1 visibility, Inverted pyramid | 2 | Fixed: the verdict comes first: *It fits right now and starts at once.* (muted). |
| 10 | Panel hierarchy | Panel text was centred by the lobby, 920px wide beside a 32rem picker; the *Asks for* captions were ~10px `h6`. | Visual hierarchy, Common region | 2 | Fixed: the lobby panel is left-aligned at the picker's width; column headers are the table's. |
| 11 | Hosted-only picker | Spec §5 asks for a muted note that the agent is optional; with only Crucible's cluster nothing said a trainee could use their own. | H10, discoverability | 2 | Fixed: *To run it on a cluster of your own instead, connect your laptop: its clusters show up here.* (one paragraph with the namespace sentence). |
| 12 | Approval card estimate | *$0.00 ($0.00/h × 2h, cluster)* for a hosted lab reads like an AWS price. | H2 match the real world | 1 | Fixed: *Free: runs on Crucible's cluster for 2h* (requests, not extensions). |
| 13 | Picker, hosted + agent | Nothing is preselected the first time when several clusters are offered; *Crucible's cluster* is the probable choice. | Design for the probable | 1 | Not changed: the spec keeps today's remembered-pick rule; *test this* with trainees. |
| 14 | Disabled start button | When the button is off (no pick, no consent, too big) it doesn't say why; the reason is in the lines above it. | H1 | 1 | Not changed: the reason sits directly above; a pattern change for every lab, out of this task. |
| 15 | Meter colour | *Free* uses the same molten fill as *Reserved*, so a full *Free* bar looks like a full cluster at a glance. | Similarity | 1 | Not changed: each bar is captioned and has its words; *test this*. |

Accessibility checks: every verdict line is `role="status"` text (never colour alone; *Over the limit* is a word);
every meter has an `aria-label` and now a visible caption; the table has column headers and `th[scope=row]` row
headers (the corner header is `sr-only` *Resource*); keyboard order is picker → consent → start, unchanged; no new
colour pairs (muted, text and `--accent-2` on panel surfaces are already in `contrast.test.ts`). High Contrast and both
light themes were checked by eye.

## Task walk-throughs after the change

- **Trainee, lab too big.** Picks Crucible's cluster → the panel's first line says it is too big and whom to tell;
  the row says which value; the button is off. Picks their own cluster instead → the panel goes and the button wakes.
- **Trainee, no room.** First line: no room right now, try later or use your own cluster. Clicking anyway gets the
  server's sentence with the numbers.
- **Approver.** The card's estimate says it is free; the panel opens with *needs your approval* (and *no room* with
  its consequence when so); one row per value with any *Over the limit*; one sentence of ask against free; meters
  for the detail.

## Before / after

Screenshots (scratchpad, not in the repo):
`/private/tmp/claude-501/-Users-adelin-Projects-Crucible/962fc61e-6f1c-4187-a79e-ff27819482f5/scratchpad/hosted-before/`
(Forge, desktop and phone) and `…/scratchpad/hosted-after/` (all four themes, both widths); the renderer is
`…/scratchpad/hosted-shots.mjs`.

- Lobby over the limit: two warnings at the bottom of a centred two-list panel and a live button → one refusal on
  top, the over value marked in its row, the button disabled.
- Lobby bigger lab: *waits for an approver* + **Ignite the forge** → *an approver decides before it starts* +
  **Request approval**.
- Own cluster picked on a cluster-wide lab: the Crucible size panel under the consent box → only the consent box.
- Approval card on a phone: 2,900px tall with one word per line → 2,240px with labelled meters on full-width rows.

## Changed

`web/src/components/ResourcesPanel.tsx` (verdict, table, room sentence, captioned meters), `web/src/lib/cluster.ts`
(`hostedGate`, `showSize`), `web/src/pages/Lab.tsx` (button label and state, panel visibility),
`web/src/components/ClusterPick.tsx` (own-cluster note), `web/src/pages/Approvals.tsx` (free estimate),
`web/src/theme/app.css`, their tests, `.claude/skills/crucible-ui/SKILL.md` (Pick before start, Resources panel),
`docs/user/trainees/cluster-and-aws-labs.md`, `docs/user/leaders/approvals-and-extensions.md`.
