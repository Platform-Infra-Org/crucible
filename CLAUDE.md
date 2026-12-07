# Crucible

A self-hosted training platform: git-sourced trainings (readings, quizzes, labs), hands-on labs that run on the
trainee's laptop (Docker), in Kubernetes, or in a shared AWS account, human scoring, cost approvals and budgets,
and forge ranks. One Go API serves a React SPA. Git is the source of truth for config and content; the UI
writes content edits back to git as a bot. Configuration and people live in Postgres.

- Spec: `docs/superpowers/specs/2026-10-05-crucible-design.md` (the authority on behaviour)
- Roadmap, coverage table (spec section → proving test), accepted deviations, decisions to revisit:
  `docs/superpowers/plans/2026-10-05-crucible-roadmap.md`
- Per-milestone plans: `docs/superpowers/plans/`; rulings made during the build: `docs/superpowers/rulings-m3-m7.md`
- Operator guides: `docs/runbooks/aws.md`, `docs/runbooks/cognito.md`
- Docs pages (`docs/*.html`), one job each; a topic lives in full on one page, and the others link to it:
  - `docs/aws-primer.html`: AWS, networking and Kubernetes concepts as questions and answers with diagrams (IAM roles,
    SCPs, VPCs and our org's spoke VPC, ALB/WAF/ACM, VPNs and Transit Gateway, Tailscale and Cloudflare Tunnel,
    WebSockets, Traefik/klipper-lb/kube-proxy/CNI, sign-in). Update it when the facts it states about our account change.
  - `docs/deploy-architecture.html`: how Crucible is built: the local stack, `cluster-check`, production on AWS (every
    component and its cost, the k3s node, RBAC and admission, backups), IAM roles (who acts as whom, and when), the IAM
    fence, an AWS lab's life, shipping a release, limits. Update it when `deploy/` or the AWS lab path changes.
  - `docs/aws-deploy.html`: every `crucible aws` step in order (including `--access ssm`, `connect` and the lab network), from `init` to the first sign-in, AWS labs, upgrades,
    teardown and troubleshooting, with how to check each one. Update it when `deploy/aws`, `internal/awsops` or
    `docs/runbooks/aws.md` changes.
  - `docs/ssm-access.html`: reaching the app over a Session Manager port-forward when the VPC has no inbound path.
  - `docs/renovate.html`: keeping dependencies current: what Renovate watches in this repo, a ready `renovate.json` and CI check for training repos, and the platform team's steps. Update it when `renovate.json` changes.
  - `docs/terraform-vs-crossplane.html`: how each would run an AWS lab, with diagrams, and the trade-offs here.
  - `docs/cli.md`: every `crucible` command and flag with its purpose, grouped by task. Update it when a command or flag
    changes (`cmd/crucible`).
  - `docs/test-guide.html`: the manual test guide: what Crucible does in brief, and a checklist of every capability
    from a fresh local stack to a real AWS sandbox. Update it when a capability or a test step changes.

## Toolchain

**Developers only.** An operator installs no toolchain: they download the `crucible` binary and Terraform (for the four commands that create or destroy resources; `crucible` carries the stacks and AWS's Session Manager plugin inside it), and
`crucible aws login` signs them in (see `docs/aws-deploy.html`).

The system Go (1.20) and Terraform are too old. The repo brings its own Go 1.26 and Terraform in `.local/tools`
(git-ignored): `make tools` installs the pinned Go, Terraform and kind there, checksum-verified, and does nothing when
they are already there (`scripts/tools.sh --dry-run` prints what it would fetch). Prefix every shell that builds or tests:

```bash
export PATH=$PWD/.local/tools/go/bin:$PWD/.local/tools:$PATH
```

Docker Desktop (arm64, ~8 GiB) is required for tests (Postgres testcontainers), the local stack and kind.

## Commands

| What | Command |
|---|---|
| Build binaries (`bin/crucible`, the only program) | `make build` |
| Embed AWS's Session Manager plugin so a locally built `crucible aws connect` works | `make plugins` (`scripts/plugin-blobs.sh --clear` undoes it; the blobs in `internal/awsops/blobs` are committed empty and filled per platform by `scripts/release-binaries.sh`) |
| Go checks | `gofmt -l cmd internal`, `go vet ./...`, `go test -race ./...` |
| Cluster integration test (build tag) | `go vet -tags cluster ./internal/labs` |
| Web | `cd web && npm test && npx tsc -b && npm run build && npm run lint` |
| Terraform (mock providers only) | `cd deploy/aws/{persistent,main,labs} && terraform test` |
| Helm chart | `bash deploy/helm/test.sh` |
| Content lint | `./bin/crucible lint examples/<repo>` |
| Run the server / print the version | `crucible serve` (environment variables only) · `crucible version` |
| Deploy a release to the AWS node | `crucible aws deploy --version vX.Y.Z` (a release or prerelease from GHCR) or `--build` (pushes `0.0.0-dev.g<sha>` from this tree; needs `docker login ghcr.io` and `helm registry login ghcr.io`); a `dev` binary with neither flag refuses. `crucible aws status` shows `release:` |
| CI (`.github/workflows`) | `checks` (every PR and main), `pr-title` (every PR), `release` (PR build; on merge: tag the merge commit, images, chart, GitHub Release with the changelog as notes; never pushes to main), `release-manual` (prerelease from any branch), `e2e` (manual). A change only to `docs/` (outside `docs/user`), root `*.md` or `.claude/` skips `checks` and `release`; `bash scripts/lint-workflows.sh` |
| Invite someone to the AWS install's Cognito pool | `crucible aws invite EMAIL [--name "Full Name"]` (always `email_verified=true`; re-run resends an unused invite) |
| Sign in to AWS | `crucible aws login` (Identity Center device flow; writes the same token cache the AWS CLI uses, so `aws sso login` is interchangeable) |
| Reach an `--access ssm` install | `crucible aws connect` (needs only your sign-in: it opens the session through the SDK and runs the Session Manager plugin embedded in the binary; keeps the tunnel open until Ctrl-C) |
| See where the config, stacks and state live | `crucible aws where` |
| Browser end-to-end, local stack | `KEYCLOAK_PORT=8082 make local-check` (port 8081 is taken on this machine) |
| Browser end-to-end on kind (cluster + AWS dry run) | `KEYCLOAK_PORT=8082 make cluster-check` |
| Leave either stack running afterwards | prefix with `KEEP=1` |
| Fresh local stack without tests | `go run ./cmd/crucible local up --keycloak-port 8082` (runs `make build`, `make toolbox`, `./scripts/seed-git.sh`, then `docker compose … up -d --build --wait`; the api imports `examples/platform` into an empty database via `CRUCIBLE_SEED_DIR`) |
| Stop it / see it | `crucible local down` (keeps the data; `--wipe` deletes the stack's volumes) · `crucible local status` |

Local users (password = username): `trainee`, `senior`, `leader`, `admin`. App at http://localhost:8080.

## Layout

- `cmd/crucible` the only program: serve, version, agent (laptop lab agent), ready (the toolbox check), lint, preview, aws …, local …
- `internal/` — one package per domain: `labs` (runners: local/cluster/aws — `runtime: terraform` + `cloud: aws`,
  alias `runtime: aws`, keyed "aws" inside — terraform estimates, metering from lab state, approvals, budgets, sweep,
  reaper, ledger), `learn` (progress, quizzes, ranks), `scoring` (submissions, Anvil), `edits` + `gitsync` (git mirror,
  write-back, content edit branches), `configapi`, `org` (Postgres-owned config and org data), `journey`, `rbac`, `auth`, `notify`, `jobs` (River), `httpapi`
  (routing, Origin guard, CSP), `content` (loader + lint, incl. hardened terraform lint), `awscloud`, `pricing`
- `internal/db/migrations` — goose, numbered; take the next free number and always write a Down
- `web/` — React 19 + Vite SPA; theme tokens in `web/src/theme/tokens.css`, styles in `web/src/theme/app.css`
- `.claude/skills/crucible-ui/` — the UI design skill (tokens, components, motion, accessibility, how to check a page)
- `examples/` — training repos (seeded into `.local/git` by `scripts/seed-git.sh`) and `platform`, the configuration
  seed every e2e starts from (imported into Postgres by `CRUCIBLE_SEED_DIR`)
- `deploy/compose` (local), `deploy/helm` (k3s), `deploy/aws/{persistent,main,labs}` (Terraform, embedded into the
  binary by `deploy/stacks.go`, so an operator needs no checkout; a checkout still wins when you run from one)

## Hard rules

- **Never create real AWS resources.** Terraform only with mock providers (`terraform test`, `validate`); AWS code is
  tested against `awscloud.Fake` or `httptest`. Real-AWS verification is a by-hand runbook step for the user.
- **Never touch `~/.kube/config` or the user's kind cluster `platform`.** `cluster-check` uses its own
  `KUBECONFIG=.local/kind/admin.kubeconfig` and only creates/deletes `crucible-m4`.
- **Docker hygiene:** this machine's Docker disk is small. Never `docker system prune` / `container prune` or remove
  other projects' containers, images or volumes. Clean only what you created (build cache and dangling images are
  OK). Run one heavy suite at a time; parallel `local-check` runs collide (shared compose project and `node_modules`).
- **Commits:** commit only your own files with the pathspec form `git commit -m "…" -- <paths>`; never `git add -A`
  or `commit -a` when other work may be in the tree. Never rewrite history or force-push. Trailer:
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- **Tests first** for behaviour changes; every security or money path keeps a test that fails without the fix.
- **Docs:** any capability change updates `docs/user` in the same commit. `go test ./internal/docs` fails when a SPA
  route, a role or a catalog block has no page, or a page covers something that no longer exists.

## UI design

- **Use the `crucible-ui` skill for any UI design or styling task** (a page, a component, a restyle, motion, a theme or
  token change). It holds the project's design patterns; read it before writing JSX or CSS.
- **Keep it current:** a change that adds, alters or removes a design pattern updates
  `.claude/skills/crucible-ui/SKILL.md` in the same commit.

## Invariants worth knowing before changing code

- Teams and roles (owner's model, 2026-10-11; `docs/superpowers/specs/2026-10-11-teams-and-training-roles-design.md`):
  one team per person with one tag (leader/senior/junior/trainee); a training is owned by one team (one run: pin,
  schedule, budget) and has participant/editor/admin roles given to emails or groups (`all`, `all_seniors`, `platform`,
  `platform_seniors`), resolved by `config.Platform.Resolve` on every read. Internally a training's run is still a
  `config.Program` under its owning team, so `(team, training)` keys mean "the owning team".
- A participant never sees a training's answer keys (rubrics — `json:"-"`, only via `ScorerView` — raw files,
  edit diffs, Anvil data, peers' uploads), **unless they may edit it**: admins and its editors and admins keep editing
  and reviewing while participating (owner's ruling, 2026-10-08; `TestEnrolledEditorsKeepEditing`).
  Participants never score their own training (admins included).
- Git is the source of truth for **training content**. Configuration and org data (settings, tiers, schedules, quotes,
  admins, the training registry, teams, tags, webhooks, budgets, training runs, training roles, pins)
  live in Postgres behind `internal/org`: validated, audited, permission-checked, versioned writes, and nowhere else (no
  git platform repo; a set `CRUCIBLE_PLATFORM_REPO` stops the server). A fresh instance needs only `DATABASE_URL` and
  `CRUCIBLE_BOOTSTRAP_ADMIN`; `CRUCIBLE_SEED_DIR` imports a YAML platform directory into an empty database once (dev,
  e2e, preview) through the same store writes. Content edits use per-edit branches merged by the bot after review,
  limited to `training.yaml` and `modules/<id>/…`. All git calls go through `gitsync.git` (isolated config,
  timeouts, `--end-of-options`); file:// remotes need `CRUCIBLE_GIT_ALLOW_FILE=1` (dev/compose only).
- Lab content runs at its exact content SHA (`trainingOf`/`Version`), never a newer version.
- Money: approvals use tiers by estimate; budgets fail closed; cluster labs run on the trainee's own cluster through
  their agent and are free; aws labs are priced by Crucible from the free AWS Price List (a fresh price refresh is
  required; stale prices fail closed). Dry run (`CRUCIBLE_AWS_LABS=dryrun`) prices aws labs from
  `CRUCIBLE_DEV_LAB_USD_PER_HOUR` and seeds fixture list prices so metering works; fixture prices never price a real lab.
  The account limit (Forge settings) counts the AWS account's bill (an AWS
  Budget, else Cost Explorer) + Crucible's meter for the last 24 h after admins' marks + what running labs reserve;
  past it, or with a bill older than 36 h, paid labs need an admin.
- AWS labs sleep with the platform (`platform_bedtime`, states `asleep`/`waking`; the server's sweep carries out a
  bedtime, `Morning()` ends it at start); teardown ends every lab first and the server clears only a kill switch set by
  `crucible aws teardown`.
- Final scores are final; an admin reset exists (`/api/admin/quiz-reset`, Anvil reset). Ranks only ever rise.
- One API replica (in-memory agent hub and locks); Helm pins `replicas: 1` and `Recreate`.
- Every state-changing request needs a same-origin Origin/Referer and a JSON or multipart body; only
  `/api/git/hook` (the shared hook secret, checked in constant time: the `X-Crucible-Secret` header, GitLab's
  `X-Gitlab-Token`, or GitHub's `X-Hub-Signature-256` HMAC of a body of at most 1 MiB; anything else is a 404) is exempt. The SPA ships a strict CSP: no inline scripts, no external hosts.
- Write prose and UI copy from the user's side of the screen, plainly; Crucible's voice is the forge metaphor.
