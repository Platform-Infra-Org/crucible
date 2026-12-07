# Crucible — Design Spec (DRAFT)

**Date:** 2026-10-05
**Status:** Draft — all grilling questions resolved; awaiting final spec review.

> *"The crucible doesn't break the metal. It reveals it."*

---

## 1. Purpose

Crucible trains new coworkers from zero to hero. It delivers **reading material**, **quizzes** (instantly scored or human-scored), and **hands-on labs** (local Docker, in-cluster Docker, or AWS), all authored as **structured git repos**. It enforces **FinOps** controls on lab spend and **RBAC** across global admins, teams, and per-training roles. The UI carries a forge/crucible motif: themes, molten animations, rank progression, quotes on loading screens.

### Goals
- Anyone with repo access can add a training, reading, quiz, or lab by pushing to git.
- Trainees get a KodeKloud-style lab experience: tasks/quizzes left, tabbed terminals right, "Check" button per task.
- No cloud lab runs without cost-aware approval; every lab dies on TTL/idle/schedule.
- The whole platform can be torn down and rebuilt from git + a DB snapshot.

### Non-goals (v1)
- Competitions / leaderboards between trainees (explicitly rejected — bad for training).
- External "overseer" role (dropped).
- Cloud providers other than AWS. Multi-tenant (multi-org) hosting.
- PR integration with specific git hosts (works with any plain git server).

---

## 2. Decisions log (from grilling session)

| Topic | Decision |
|---|---|
| Scale | < 100 users, single org |
| Hosting | Kubernetes (Helm chart) |
| SSO | Generic OIDC. On AWS: Amazon Cognito user pool (invite-only, email username, optional MFA, in the persistent stack). Locally: Keycloak container |
| Source of truth | Config + content in **git**; runtime data in **Postgres** |
| UI → git writes | Config changes = direct bot commit; content edits = Crucible-native review then merge |
| Git host | Generic git (SSH/HTTPS), polling + optional webhook |
| Repo layout | 1 platform repo + N content repos |
| Per-training roles | Assigned in UI (with defaults), persisted to platform repo |
| Trainings scope | Global catalog; enrollment, scoring, approvals per team |
| Lab approval | Cost-tiered |
| Approval timeout | Escalate after N hours |
| Lab runtimes | Per lab: `cluster` (sysbox pod), `local` (trainee laptop via agent), `aws` |
| AWS isolation | One shared account, tag + IAM permission boundary |
| Lab checks | Script per task, exit 0 = pass, stdout = feedback |
| Lab timer & idle | Countdown to the earliest of TTL / schedule end / budget cap; "Are you still there?" modal before idle destroy; browser notifications when tab is hidden |
| Task setup | Optional per-task and lab-level setup scripts (break-fix scenarios), run out of band on first task open |
| Progression | Configurable per training: `linear` (gated) or `free` |
| Instant quiz types | single/multi choice, exact/regex, ordering/matching, terminal-inspection |
| Human-scored items | free text, file/link uploads, lab submissions (incl. override), live sign-offs |
| FinOps v1 | TTL + idle destroy, schedules, budgets + hard caps, Crucible's own estimate from list prices (2026-10-12), in-app dashboard |
| Teardown | Global lab kill switch **and** full platform hibernate/restore |
| Extras approved | Forge ranks, `crucible lint`/preview CLI, email + Slack/Teams notifications, journey view (mentor pairing removed 2026-10-11) |
| Themes | Built-in set, per-user choice, admin default |
| Motion | Rich, fully disabled under `prefers-reduced-motion` or user toggle |
| Release | Everything in one release (built in dependency order, §15) |
| Architecture | Go modular monolith + React SPA (§3); Educates rejected (§3) |
| Git access | All repos on one git server, one bot credential |
| Score privacy | Trainees cannot see other trainees' scores |
| Cluster | Default: single-node k3s on one EC2 instance (cheapest, §9.4). Bring-your-own cluster supported; EKS optional |
| AWS cost | ~$50/month on business-hours schedule, ~$130 24/7 (§9.4) |
| Snapshots | Separate persistent S3 bucket (own terraform stack, never touched by teardown) |
| Escalation default | 4 business hours (counted inside schedule window) |
| Cost tiers | No defaults — set at install in `platform.yaml` |
| Ranks | A sword per training (% of that training) and a smith rank across Crucible (experience); see 2026-10-11-smith-and-sword-ranks-design.md |

---

## 3. Architecture

```
                 ┌───────────────────────── Kubernetes ─────────────────────────┐
 Browser ──HTTPS─┤  Traefik ingress (k3s bundled, Let's Encrypt)                 │
   │             │  crucible-api (Go monolith) ── Postgres                       │
   │  WS (PTY)   │     modules: auth · rbac · gitsync · content · assessment ·   │
   └─────────────┤              labs · finops · notify · journey · platform      │
                 │     River job queue (in Postgres)                             │
                 │  lab namespaces: lab-<id> (sysbox pods, workspace pods)       │
                 │  terraform runner Jobs (AWS labs)                             │
                 └───────────────────────────────────────────────────────────────┘
 Trainee laptop: crucible-agent ──outbound WS──► crucible-api
 Git server ◄── bot (clone/pull/push) ── gitsync
 AWS shared lab account ◄── terraform Jobs / plan pods / CUR 2.0 export (S3)
 Keycloak / OIDC IdP ◄── auth
```

- **One Go binary** (`crucible-api`) with internal modules that talk only through Go interfaces; each module owns its tables. Monolith because <100 users; module boundaries let us split later if ever needed.
- **Postgres** for runtime data; **River** (Postgres-backed job queue) for async work: sync, provisioning, TTL sweeps, escalations, notifications, cost ingestion.
- **React + Vite SPA**, served as static files by `crucible-api` (one container image), xterm.js for terminals, Framer Motion for animation, CSS custom-property design tokens for themes.
- **Lab runners** behind one interface:
  ```go
  type Runner interface {
      Provision(ctx, lab LabSpec, inst Instance) error
      Terminals(inst Instance) []TerminalSpec
      OpenPTY(ctx, inst Instance, terminal string) (PTY, error)
      RunScript(ctx, inst Instance, s ScriptSpec, env map[string]string) (ScriptResult, error) // checks + setups, out of band
      Destroy(ctx, inst Instance) error
  }
  ```
  Implementations: `ClusterRunner`, `LocalAgentRunner`, `AWSRunner` (AWSRunner = terraform Job + a `ClusterRunner` workspace pod for the terminals).
- **CLIs** (Go, single binaries): `crucible` (lint, preview, hibernate, up) and `crucible-agent` (local labs).

Alternatives considered:
- **Microservices** — ops overhead without benefit at this scale.
- **Educates as the `cluster` runner** — Educates (Apache-2.0) provides isolated per-user K8s sessions, docker-in-session, an examiner (check scripts), a portal REST API, and iframe embedding. But it covers only one of the three runtimes, and has no quizzes/stored scores, team RBAC, approvals, or FinOps. The `local` runner forces us to build the PTY proxy + xterm tabbed terminal UI anyway, so Educates would save only the namespace/sysbox provisioning — while adding a second system to operate, a lab.yaml → Workshop CRD translation, and an iframe UI that resists the forge theme and our left-panel task/check/quiz flow. Rejected; revisit only if the cluster runner proves harder than expected.

---

## 4. Repositories

### 4.1 Platform repo (one)
```
crucible-platform/
  platform.yaml          # org settings: default theme, escalation hours, cost tiers, rank thresholds, notification webhooks, snapshot bucket
  admins.yaml            # global admins (by OIDC email/subject)
  quotes.yaml            # extra loading-screen quotes (built-ins always present)
  trainings.yaml         # registry: training id → content repo URL + ref (branch, tag or commit) + folder (default: root)
  teams/
    <team-id>/
      team.yaml          # name, leaders, seniors, juniors, trainees
      budget.yaml        # monthly budget + hard cap (USD), per-training sub-budgets
      programs/
        <training-id>.yaml   # team's enrollment of a global training (see 4.3)
```

### 4.2 Content repo (one per training)
```
<training-repo>/
  training.yaml          # id, title, description, maintainers, progression: linear|free, modules order, pass thresholds, estimated hours
  modules/
    01-intro/
      module.yaml        # title, items order, completion rule
      reading/*.md       # Markdown (+ mermaid, code blocks, images in assets/)
      quiz.yaml          # questions (see 4.4)
    02-docker-basics/
      module.yaml
      lab/
        lab.yaml         # runtime, terminals, TTL, tasks (see 4.5)
        compose.yaml     # for runtime cluster|local
        terraform/       # for runtime aws
        tasks/01-*.md    # task instructions
        checks/01-*.sh   # check scripts
  assets/
```

### 4.3 Program file (team × training) — written by UI, readable by humans
```yaml
training: k8s-fundamentals
pinned_ref: 3f2c9ab            # content commit trainees run; manager bumps it in UI
roles:
  manager:  [alice@corp]       # defaults: team leader
  scorers:  [bob@corp, carol@corp]   # defaults: seniors
  approvers: [alice@corp]      # defaults: team leader
enrolled: [dave@corp, erin@corp]
schedule: business-hours       # named schedule from platform.yaml, or inline windows
lab_defaults: { ttl: 4h, idle_timeout: 45m, max_extension: 1h }
budget_usd_month: 150
```

### 4.4 Quiz schema (excerpt)
```yaml
pass_threshold: 0.8
questions:
  - id: q1
    type: single            # single | multi | exact | regex | order | match | terminal | text | upload | signoff
    prompt: "Which command lists running containers?"
    options: ["docker ps", "docker ls", "docker run"]
    answer: 0
    points: 1
  - id: q2
    type: terminal          # answered by inspecting the lab; validated by a check script
    prompt: "What port is the nginx container listening on?"
    check: checks/q2.sh     # receives answer in $CRUCIBLE_ANSWER
  - id: q3
    type: text              # human-scored
    prompt: "Explain when you'd choose a StatefulSet over a Deployment."
    rubric: "Mentions stable identity, ordered rollout, persistent volumes."
    points: 5
```
`text`, `upload`, `signoff` → human-scored. Everything else → instant.

### 4.5 Lab manifest
```yaml
id: docker-networking
runtime: cluster            # cluster | local | terraform (with cloud: aws; aws is an alias)
ttl: 2h
idle_timeout: 30m
idle_warning: 5m            # "Are you still there?" shown this long before idle destroy
task_order: linear         # linear (default) | free
terminals:                  # one tab each
  - { name: host,  service: workstation }
  - { name: db,    service: postgres }
tasks:
  - id: t1
    instructions: tasks/01-create-network.md
    check: { script: checks/01.sh, run_in: workstation, timeout: 30s }
    points: 2
    hints:                  # revealed one at a time, in order (see §8.4)
      - text: "Look at `docker network --help`."
      - text: "You need the `create` subcommand with `--driver bridge`."
        cost: 0.5           # points deducted if revealed (default from lab-level hint_cost, else 0)
      - file: hints/01-solution.md   # final hint may be the full solution
        cost: 1
  - id: t2
    instructions: tasks/02-inspect.md
    quiz: q2                # inline terminal quiz in the task panel
  - id: t3
    instructions: tasks/03-design.md
    human_review: true      # scorer reviews / may override
  - id: t4                  # break-fix task (see §8.5)
    instructions: tasks/04-fix-nginx.md
    setup: { script: setup/04-break-nginx.sh, run_in: workstation, timeout: 60s }
    check: { script: checks/04.sh, run_in: workstation, timeout: 30s }
    points: 3
# runtime: terraform + cloud: aws (or runtime: aws) only; see 2026-10-12-free-finops-and-terraform-mode-design.md:
aws:
  region: eu-west-1         # required
  max_hourly_usd: 0.50      # Crucible's own estimate (plan priced from AWS list prices) must not exceed this
  prices: { aws_kinesis_stream: 0.015 }        # USD/h for types Crucible can't price; lint refuses any other
  usage: { aws_s3_bucket.data: { storage_gb: 5 } }   # monthly usage of usage-priced resources, by address
```

---

## 5. Identity & RBAC

### 5.1 Authentication
OIDC authorization-code + PKCE against the configured IdP: an Amazon Cognito user pool on AWS (setup guide: `docs/runbooks/cognito.md`), Keycloak for local development. Users are auto-provisioned on first login; identity key = OIDC `sub`, matched to git config by email. `crucible-agent` authenticates with a **pairing token** the trainee generates on the *Connect your laptop* page (shown once, stored hashed, revocable). This works with any OIDC provider, including those without device-code support. A bootstrap admin email in Helm values exists only to seed `admins.yaml` on first start.

### 5.2 Roles
Superseded on 2026-10-11 by `2026-10-11-teams-and-training-roles-design.md`, which is the authority; in short:
- **Global:** `admin` — everything, including kill switch, hibernate, budgets, cross-team views, adding and moving people.
- **Team tags:** `leader`, `senior`, `junior`, `trainee`; one team per person, one tag each, one or more leaders.
- **Per training (owned by one team):** `participant`, `editor`, `admin`, each given to people or groups
  (`all`, `all_<tag>s`, `<team>`, `<team>_<tag>s`). The owning team's leaders, seniors and juniors manage it.
- **Mentors:** removed (2026-10-11); a team's leaders and seniors follow its people.

### 5.3 Permission matrix

| Action | admin | team leader | senior / junior (owning team) | trainee | training admin | editor | participant |
|---|---|---|---|---|---|---|---|
| Add, remove, move people; create/delete teams | ✓ | | | | | | |
| Change tags in own team | ✓ | ✓ | | | | | |
| Register a training (for own team) | ✓ | ✓ | ✓ | | | | |
| Give a training's roles, source, pin, schedule/TTL, delete it | ✓ | ✓ (owning team) | ✓ | | ✓ | | |
| Give a training to another team | ✓ | | | | | | |
| Take training / request lab | | | | | | | ✓ |
| Score human items, propose and review content edits | ✓ | | | | ✓ | ✓ | |
| Approve lab request (within tier) | ✓ | tier 2 (owning team) | | | tier 1 | | |
| View progress | ✓ | own team's people, owned trainings | owned trainings (seniors: own team's people) | own | ✓ | ✓ | own |

`maintainers` in `training.yaml` grant nothing.

Rules: nobody approves their own lab request or scores their own submission. A trainee sees only their own scores.

---

## 6. Git sync & content pipeline

- **gitsync** keeps a bare mirror of the platform repo and each registered content repo. Triggers: poll every 60 s, plus `POST /api/git/hook/<repo>` (any host's webhook, shared secret).
- On new commit: parse + validate (same validator as `crucible lint`). **Valid →** store as a new content version (by SHA). **Invalid →** keep previous active version, show errors on the admin *Forge Status* page, notify maintainers.
- Programs pin a SHA. In-progress attempts finish on their pinned version; manager bumps via UI (diff summary shown first).
- **Config writes (UI → platform repo):** bot commits directly with message `crucible: <action> by <user email>` and a `Crucible-Actor:` trailer. Optimistic concurrency: fetch → apply → push; on non-fast-forward, rebase and retry up to 3×; a true conflict returns an error to the user. DB caches config but git is authoritative — a manual git edit wins on next sync.
- **Content edits from UI:** pushed to branch `crucible/edit/<edit-id>`; Crucible shows rendered preview + diff; a training maintainer other than the author approves → bot merges to the tracked branch (merge commit); paths are relative to the training's folder. A training that follows a tag or a commit takes no edits from the UI. Merge conflict → edit marked *stale*, author re-edits on fresh base.
- **`crucible lint <repo>`**: schema validation, broken links/assets, referenced scripts exist and are executable, check scripts `shellcheck`ed, quiz answers within option ranges, AWS labs name a region and use only resource types Crucible prices, lists as free, or the lab declares under `aws.prices` (offline; the plan-based estimate is checked against `max_hourly_usd` when the lab is shown).
- **`crucible preview <repo>`**: runs the SPA + a local content server against the working tree (reading, quizzes, and `local`-runtime labs).

---

## 7. Learning & assessment

- **Training → modules → items** (reading, quiz, lab). `progression: linear` locks module N+1 until module N meets its completion rule (`all_items` or `score >= threshold`); `free` locks nothing.
- **Reading:** Markdown rendered with syntax highlighting, mermaid, callouts; "mark as read" + scroll tracking.
- **Instant quizzes:** scored server-side; answers never sent to the client before submission. Attempts limit and cooldown configurable per quiz (default unlimited, no cooldown); best score counts.
- **Human scoring:** submissions land in the program's **Scoring Queue** (Anvil view): filter by training/trainee/type, rubric shown, score + written feedback, return-for-rework. Lab submissions show the check results, a terminal transcript (recorded PTY output), and uploaded artifacts; scorers can override auto-check results with a reason (audited). Live **sign-offs** are created by a scorer ("Mark passed after live demo") with notes.
- **Ranks:** a sword rank per training (Ore to Masterwork, by % of that training) and a smith rank across Crucible (Bellows Hand to Grandmaster, by experience); ranks only rise. Smith ranks show with people's names, sword ranks to the trainee and on Journey rows the viewer can see. No leaderboards. See `2026-10-11-smith-and-sword-ranks-design.md`.

---

## 8. Labs

### 8.1 Lifecycle
```
requested ─► pending_approval ─► approved ─► provisioning ─► ready ─► (expiring) ─► destroying ─► destroyed
     │              │  └─escalated─┘                │                                   ▲
     └─auto-approved┘ └─► rejected / expired        └─► failed ─────────────────────────┘
```
Every transition is a River job, idempotent, recorded in `lab_events`. `failed` always attempts destroy; stuck destroys alert admins.

### 8.2 Runtimes
- **cluster** — Helm charts installed by the trainee's agent on a cluster of their kubeconfig (spec `2026-10-11-cluster-labs-on-your-cluster-design.md`); free, self-reported.
- **local:** trainee installs `crucible-agent` (macOS, Linux, Windows/WSL2; requires Docker). Agent logs in (device code), holds an outbound WebSocket to the API, receives the compose bundle, runs it, streams PTYs, runs checks. Check results from local labs are flagged **self-reported**; a program can require human review for them. No cloud cost → always auto-approved.
- **aws** (`runtime: terraform` + `cloud: aws` since 2026-10-12; `runtime: aws` is an alias): a terraform runner Job (`terraform apply` with the lab's module, state in S3 keyed by lab id) plus a cluster **workspace pod** (aws cli, terraform, kubectl…) for the terminals. Credentials: STS `AssumeRole` into a lab role with **permission boundary** and session tag `crucible:lab-id=<id>`; IAM conditions require that tag on create (`aws:RequestTag`) and on modify/delete (`aws:ResourceTag`). Provider `default_tags` add `crucible:lab-id`, `crucible:team`, `crucible:training`. Destroy = `terraform destroy`, then a tag sweep via Resource Groups Tagging API. A nightly **reaper** lists all tagged resources with no live lab and deletes them, and reports untagged resources created by lab roles (CloudTrail) to admins. Known limitation: shared-account isolation is best-effort — services without tag-condition support are excluded from lab roles by the boundary.

### 8.3 Lab UI (KodeKloud-style)
- **Left panel (≈40%):** task list with status pips; current task's Markdown; inline terminal-quiz input; **Check** button (spinner → spark burst on pass, shake + feedback on fail); **Hint** button (§8.4).
- **Header bar:** lab timer (§8.6), lab name, runtime badge, "End lab" button.
- **Right panel:** xterm.js terminal with **tabs**, one per `terminals` entry (plus "+" for extra shells on the same service); reconnect on drop; copy/paste; font size control.
- Resizable splitter; collapse left panel; full-screen terminal mode.
- Loading/provisioning screen: molten crucible animation + rotating quotes + live provisioning log stream.

### 8.4 Hints
- Each lab task may define an ordered list of **hints** (inline `text` or a Markdown `file`) in `lab.yaml`; authors typically escalate from a nudge to the full solution.
- The **Hint** button reveals the next hint only; earlier hints stay visible. Before revealing a hint with a cost, the UI shows a confirm: "This hint costs 0.5 points."
- **Cost:** per hint `cost`, falling back to lab-level `hint_cost`, else 0. Deductions apply to the task's points and never go below 0.
- Hint text is fetched from the server on reveal, never shipped to the client in advance.
- Every reveal is recorded in `hint_reveals`. Scorers see hints used next to check results; the journey view treats a revealed final hint as a "stuck" signal.
- `crucible lint` checks that hint files exist and that each cost is ≥ 0 and ≤ the task's points.

### 8.5 Task setup scripts (break-fix and scenario prep)
- Any task may declare `setup: { script, run_in, timeout }`. The script prepares the scenario for that task, e.g. corrupting a config, stopping a service, filling a disk, or deleting a route. The trainee's job is to diagnose and fix it, and the task's check script verifies the fix.
- A lab may also declare a lab-level `setup` that runs once, after the lab reaches `ready` and before the trainee gets the terminals.
- **When a task's setup runs:** the first time the trainee opens that task. In a lab with `task_order: linear` (the default), a task opens only after the previous one passes, so breakage never collides with earlier work. With `task_order: free`, each task's setup still runs on first open, and authors must make setups independent of each other.
- **Execution:** like checks, setup runs out of band (exec for `cluster`, agent for `local`, the workspace pod with lab credentials for `aws`), never inside the trainee's terminal session. Its output is hidden from the trainee and stored for scorers/maintainers. The task panel shows "Preparing scenario…" with the forge loader until it finishes; the Check button is disabled meanwhile.
- **Rules for authors:** setup must be idempotent (safe to re-run) and must exit 0 on success.
- **Failure:** a non-zero exit or timeout is retried once. If it still fails, the task is marked *setup failed*, the trainee sees "This scenario couldn't be prepared", maintainers are notified, and the trainee can skip the task without penalty or restart the lab.
- **Reset scenario:** a per-task button re-runs the task's setup (only for tasks with `setup`, once per 5 min). It's for when the trainee has made things worse; it does not undo other changes, so authors should write setups that converge to the broken state rather than assume a clean one.
- **Integrity:** setup scripts are never sent to the browser. In `local` labs the trainee could read them on their own machine, which is acceptable because local results are already flagged self-reported.
- `crucible lint` checks that setup scripts exist and are executable, and that `run_in` names a service or terminal defined in the lab. `crucible preview` runs setups so authors can test their break-fix scenarios locally.

### 8.6 Lab timer and idle check
**Timer**
- Always visible in the lab header. It counts down to the lab's **effective end** = the earliest of: TTL expiry, the end of the program's schedule window, and the team/program hard budget cap being reached (AWS labs, projected from the hourly estimate).
- A tooltip/label says which limit applies ("Ends at schedule close, 19:00").
- The server is authoritative: the client receives `ends_at` plus the server time and corrects for clock skew; the countdown re-syncs on every WebSocket reconnect. Multiple open tabs show the same value.
- **States:** normal (> 15 min) → **cooling** (≤ 15 min: amber, ember glow) → **critical** (≤ 5 min: red, slow pulse). Under reduced motion the colours change without the glow/pulse.
- **Warnings** at 15 and 5 min: an in-page toast, plus a browser notification and a title-bar badge ("⏳ 5 min · Crucible") if the tab is in the background. Browser notification permission is requested on the trainee's first lab, with an explanation; denying it only drops the background notification.
- **Extend:** a button beside the timer while extension is allowed (once per lab, up to the program's `max_extension`, never past the schedule window or hard cap). Extensions that push the estimate over the approver's tier go back through approval, and the timer shows "Extension pending".
- **At zero:** terminals freeze, a "The forge has cooled" screen appears with a summary (tasks passed, points, hints used), and the lab is destroyed. Scores and task results are kept. Requesting the same lab again creates a fresh environment; passed tasks stay passed, and the trainee resumes at the first unfinished task (its setup runs again).

**Idle check ("Are you still there?")**
- **Activity** = keystrokes in any terminal, Check/Hint/quiz actions, or task-panel interaction (scroll, task switch) — tracked client-side and sent as a heartbeat at most once a minute. Merely having the tab open is not activity. A long-running command producing output does not count either, so authors of labs with long waits should raise `idle_timeout`.
- When `idle_warning` (default 5 min) remains before `idle_timeout`, a modal appears: **"Are you still there? The forge is cooling…"** with a countdown and an **"I'm here"** button. If the tab is in the background, the same browser notification and title badge are used.
- "I'm here" (or any activity) resets the idle clock and dismisses the modal in all open tabs.
- If the countdown runs out: `cluster`/`aws` labs are destroyed exactly as at TTL zero, with "Your lab was closed after N minutes of inactivity". `local` labs have their containers stopped (no cloud cost, but frees the trainee's machine).
- Idle and timer warnings are in-app/browser only. No email or Slack, since they would arrive too late to act on.
- Lab-level settings in `lab.yaml`: `idle_timeout`, `idle_warning`; program-level `max_extension` in the program file. Lint rejects `idle_warning >= idle_timeout`.

---

## 9. FinOps

### 9.1 Request & approval
1. Trainee requests a lab → Crucible computes **estimate**: `aws` = Crucible's own hourly price × requested TTL (a read-only `terraform plan` per content version, priced from the free AWS Price List; spec `2026-10-12-free-finops-and-terraform-mode-design.md` §2, which replaced infracost); `local` and `cluster` = $0.
2. **Cost tiers** (`platform.yaml`; no built-in defaults — install fails validation until set):
   - `local`, `cluster` → always auto-approved.
   - Estimate ≤ `tier1_usd` → program **approver**.
   - Estimate ≤ `tier2_usd` → team **leader**.
   - Above → global **admin**.
3. Approver sees: estimate, the team's month-to-date spend vs budget, the program's spend, the trainee's recent lab history, the active schedule window.
4. **Hard cap:** if estimate would exceed team or program monthly hard cap → request blocked; only admin can override (audited).
5. **Escalation:** unanswered after `escalation_hours` (default **4 business hours**, counted only inside the program's schedule window) → escalates one tier up (approver → leader → admin) with notification; trainee sees status throughout.

### 9.2 Cost controls
- **TTL** (hard max lifetime) and **idle timeout** per lab, surfaced to the trainee as the lab timer and the "Are you still there?" prompt (§8.6).
- **Schedules:** named windows (e.g. `business-hours: Mon–Fri 08:00–19:00 Europe/Bucharest`). Labs can't be requested outside windows; running labs are destroyed at window end (warned 15 min ahead).
- **Budgets:** monthly per team and per program; 80% alert, 100% hard cap.
- **Global kill switch** (admin): destroys all running labs immediately and blocks new requests until re-enabled.

### 9.3 Cost data & dashboard
- Live spend = metered spend per running AWS lab (its Terraform state at list prices, read after its apply and every 15 minutes while it runs), else the runtime estimate. Billed AWS spend = the free CUR 2.0 billing export (written daily by AWS), read every six hours from S3, before credits, and grouped by the `crucible:lab-id` cost-allocation tag; it replaces metered spend once settled (48 h after the lab ends). A free AWS Budget alerts admins as a backstop. No Cost Explorer. See `2026-10-12-free-finops-and-terraform-mode-design.md` §3.
- **FinOps page** (themed, in-app): spend by team / training / lab over time, budget burn-down, running labs with cost-so-far and time-to-death, top spenders, estimate-vs-actual accuracy, reaper findings.

### 9.4 Deployment, hibernate & restore
**Default AWS deployment (cost-optimised, < 100 users):** one EC2 instance running single-node **k3s** (still Kubernetes, same Helm chart), in the default VPC's public subnet, with no NAT gateway, load balancer, EKS control plane or RDS.

| Component | Choice | ≈ USD/month (eu-west-1) |
|---|---|---|
| Node | `t3a.xlarge` (4 vCPU, 16 GiB) on-demand; runs Crucible, Postgres, Traefik and `cluster` labs | 24/7: ~119 · business hours only (11 h × 22 d): ~40 |
| Disk | 60 GiB gp3 root (k3s, Postgres data, lab images) | ~5.3 |
| Public IP | 1 Elastic IP (public IPv4 is billed hourly) | ~3.7 |
| TLS + ingress | k3s's bundled Traefik with built-in Let's Encrypt (ACME) | 0 |
| Database | Postgres 18 StatefulSet on the node's disk | 0 |
| Snapshots + uploads | S3 (SSE-S3, 30-day lifecycle) | < 1 |
| Access | SSM Session Manager, no SSH port | 0 |
| Sign-in | Amazon Cognito user pool, Essentials tier (≤ 10,000 monthly active users free) | 0 |
| Start/stop | EventBridge Scheduler calling EC2 Start/StopInstances directly | ~0 |
| **Total** | | **~50 business hours · ~130 24/7** |

For comparison, an EKS-based setup (control plane ~73 + ALB ~20 + NAT ~35 + RDS ~15 + nodes) starts above ~200/month. Upgrade path when one node is not enough: add k3s agent nodes (spot) for `cluster` labs, or move to the optional EKS module.

**Instance role and IMDS:** the instance profile can write to the snapshot bucket. IMDSv2 is required with hop limit 1, so no pod on the pod network gets a token; the API and the backup CronJob, which use the role, run with `hostNetwork` (hosted cluster labs spec, section 10). Lab pods are also blocked from `169.254.169.254` by NetworkPolicy.

**Hibernate levels**
- **Sleep (scheduled, default for the AWS deployment):** labs are already destroyed at schedule-window end (§9.2). 30 minutes later, EventBridge Scheduler stops the instance and starts it again before the next window opens. While stopped, only disk, Elastic IP and S3 cost money (~10/month). `crucible aws wake` / `crucible aws sleep` do the same on demand.
- **Full teardown:** `crucible aws teardown` takes a final snapshot, then runs `terraform destroy` on `deploy/aws/main`. Only the persistent stack is left.
- **Restore:** `crucible aws up` runs `terraform apply` on `deploy/aws/main`. Cloud-init installs k3s, sysbox and the Helm release. On first start, an empty database is restored from the latest snapshot in the persistent bucket, then gitsync loads config and content.
- **Persistent stack:** `deploy/aws/persistent/` creates the snapshot bucket (versioned, SSE-S3) and the terraform-state bucket once. Teardown never touches it.
- **Other clusters:** the Helm chart installs into any Kubernetes cluster (bring-your-own). There, teardown removes only Crucible, lab namespaces and its PVCs.
- Snapshots run nightly regardless (pg_dump CronJob, 30-day retention).

---

## 10. Notifications
Channels: email (SMTP) and Slack/Teams incoming webhooks (per team in `team.yaml`). Events: lab request pending / escalated / approved / rejected; submission awaiting scoring; scored/returned; budget 80%/100%; content sync failure; smith rank-up (to the trainee). Users can mute per event type (email) in settings.

## 11. Journey view
- Mentors and the mentor dashboard were removed on 2026-10-11.
- **Journey view** (leaders, seniors, a training's managers, editors and admins): per trainee, a module-by-module **heat map** — cold (not started) → glowing (in progress) → forged (completed) — with "stuck" flags: ≥3 failed checks on the same task, the final (solution) hint revealed, no activity for 5 business days, or a submission returned twice.

---

## 12. UI & UX

- **Themes** (design tokens via CSS custom properties; per-user choice, admin default):
  - **Forge** — dark charcoal, ember orange/molten gold accents (default)
  - **Anvil** — light steel greys, iron blue accents
  - **Quench** — deep navy, cool cyan accents
  - **High Contrast** — WCAG AAA
- **Motion:** molten-metal fill progress bars, ember particles on the loading screen, spark burst on a passed check, hammer strike + glow on rank-up, heat-shimmer on hovering cards. All motion off under `prefers-reduced-motion` or the user's "Calm forge" toggle; essential state changes still show statically.
- **Quotes:** loading and provisioning screens rotate quotes (built-in set + `quotes.yaml`), e.g. *"Steel is forged in fire."*, *"Pressure makes diamonds; heat makes blades."*
- **Navigation:** Hearth (home/dashboard) · Trainings · Labs · Anvil (scoring queue) · Ledger (FinOps) · Forge Status (admin) · Team.
- **Accessibility:** keyboard-navigable everything (including terminal tab switching), focus rings, ARIA live regions for check results, contrast checked per theme.

## 13. Data model (Postgres, core tables)
`users`, `teams_cache`, `programs_cache` (git mirrors, rebuildable) · `content_versions` (repo, sha, parsed manifest JSON, valid, errors) · `enrollments` · `item_progress` · `quiz_attempts` · `submissions` (type, payload, files → object storage) · `scores` (auto/human, scorer, override reason) · `lab_instances` (runtime, state, program, requester, ttl, estimate) · `lab_requests` + `approvals` (tier, approver, escalations) · `lab_events` · `check_runs` (stdout, exit code, self_reported) · `hint_reveals` (lab instance, task, hint index, cost, timestamp) · `setup_runs` (lab instance, task or lab-level, attempt, exit code, output, duration) · `terminal_transcripts` (object storage ref) · `cost_samples` (estimates) + `lab_resources` (metered) + `cost_actuals` (billing export) + `prices` (list prices) · `notifications` · `audit_log` (every privileged action, git commit SHA where applicable) · `sword_ranks` · `smiths`.
Files (uploads, transcripts, snapshots) → S3-compatible object storage.

## 14. Errors, security, testing

**Errors**
- Provisioning failure → `failed`, automatic destroy, trainee sees the log tail and can re-request (no re-approval if within 1 h).
- gitsync failure → previous version stays live; Forge Status shows the error; maintainers notified.
- Git push conflict on config → user sees "Someone changed this in git, reload".
- Agent disconnect → terminals show reconnecting; lab keeps running until idle/TTL.
- Billing export missing or late → dashboard marks billed figures stale; metered spend and estimates still enforce caps. Price data missing or older than 30 days → aws labs can't be estimated or requested.

**Security**
- Check scripts and lab containers never run in the API pod; cluster labs are namespace-isolated with quotas and network policies; sysbox (no privileged pods).
- AWS lab credentials are short-lived (1 h, auto-refreshed), scoped by permission boundary; never exposed to the browser except inside the workspace pod's shell.
- Quiz answers and check scripts are never sent to the client.
- Bot git credential and IdP client secret in K8s Secrets; all privileged actions in `audit_log`.
- Local-runtime results are marked self-reported.

**Testing**
- Go unit tests per module; integration tests with Postgres (testcontainers); runner tests against kind + sysbox; AWS runner tested against a real sandbox account in a nightly job (LocalStack for fast CI).
- `crucible lint` runs against a fixture content repo with known-good and known-bad cases.
- Frontend: component tests (Vitest) + Playwright e2e for: SSO login, read → quiz → lab → check pass, approval flow, scoring queue.
- Ship a **sample content repo** ("Forge 101": Docker basics, one cluster lab, one local lab, one AWS lab) that doubles as the e2e fixture and the authoring example.

## 15. Build order (single release, dependency-ordered)
1. Skeleton: Go API, Postgres, River, React shell, themes/tokens, OIDC login, Helm chart.
2. gitsync + platform repo config + RBAC + config write-back.
3. Content model + `crucible lint`/`preview` + sample repo + reading + instant quizzes + progression.
4. Cluster runner + lab UI (tasks/terminal tabs/checks) + TTL/idle.
5. Approvals (tiers, escalation) + schedules + kill switch + notifications.
6. Human scoring queue + submissions + sign-offs.
7. Local agent runner.
8. AWS runner + infracost + reaper + Cost Explorer ingestion + budgets/caps + FinOps page (infracost and Cost Explorer replaced by Crucible's own pricing and the billing export on 2026-10-12).
9. Hibernate/restore + snapshots + `deploy/` terraform.
10. Forge ranks, mentor/journey view, content edit review flow, motion polish, quotes.

## 16. Open questions
None — all resolved in the decisions log (§2). Cost tier values are chosen at install time.
