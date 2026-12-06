export type User = { id: number; email: string; name: string; theme: string; calm_motion: boolean; avatar: string }
export type Me = { user: User; is_admin: boolean; default_theme: string; teams: string[]; can_approve: boolean; can_score: boolean; can_view_spend: boolean; can_edit_content: boolean; can_manage_trainings: boolean }
export type TeamSummary = { id: string; name: string; role: string }
export type Tag = 'leader' | 'senior' | 'junior' | 'trainee'
// A training's roles: emails and group refs (all, all_seniors, <team>, <team>_seniors, …).
export type Access = { participants: string[]; editors: string[]; admins: string[] }
export type LabDefaults = { ttl: string; idle_timeout: string; max_extension: string }
// A training's one run, under the team that owns it.
export type ProgramConfig = {
  training: string; title: string; team: string; version: number; inline_schedule?: object; roles: Access; resolved: Access
  schedule: string
  lab_defaults: LabDefaults; budget_usd_month: number; review_self_reported: boolean; can_manage: boolean
  running_sha: string; head_sha: string; pinned_ref: string
}
// The trainings page (/api/org/trainings): the trainings the caller manages or edits.
export type ManagedTraining = {
  id: string; title: string; available: boolean; team: string; repo?: string; ref?: string; path?: string; can_manage: boolean; program?: ProgramConfig
}
export type TrainingsAdmin = {
  is_admin: boolean; can_create: boolean; my_team: string; schedules: string[]; teams: { id: string; name: string }[]; trainings: ManagedTraining[]
  repos?: { id: number; url: string }[] // the connected repositories a training can be registered from
}
export type Person = { email: string; name: string; team: string; tag: Tag | ''; smith?: SmithRef }
export type People = { people: Person[]; groups: string[] }
export type Changes = { commits: string[]; stat: string; more?: boolean }
export type Member = { email: string; name: string; tag: Tag; smith?: SmithRef }
export type TeamView = {
  id: string; name: string; members: Member[]
  budget?: { version: number; monthly_usd: number; hard_cap_usd: number }; programs: ProgramConfig[]; schedules: string[]; version: number
  can_edit_team: boolean; is_admin: boolean
}
export type ProgramCard = { team: string; team_name: string; training: string; title: string; description: string; percent: number; available: boolean }
export type ItemView = { kind: 'reading' | 'quiz' | 'lab'; id: string; title: string; status: 'new' | 'in_progress' | 'pending_review' | 'complete' }
export type ModuleView = { id: string; title: string; locked: boolean; complete: boolean; items: ItemView[] }
export type Outline = { team: string; training: string; title: string; description: string; progression: string; percent: number; modules: ModuleView[] }
export type Choice = { id: number; text: string }
export type PublicQuestion = { id: string; type: string; prompt: string; points: number; options?: Choice[]; left?: string[]; right?: Choice[]; human?: boolean; submission?: Feedback }
export type QuizView = { pass_threshold: number; questions: PublicQuestion[]; status: string; attempts_left?: number; next_attempt_at?: string }
export type QuizResult = { score: number; max: number; percent: number; passed: boolean; correct: Record<string, boolean>; pending_human: boolean; status: 'in_progress' | 'pending_review' | 'complete' }
export type Terminal = { name: string; service: string; size?: string } // size: COLSxROWS, a fixed-size terminal
export type TaskStatus = 'locked' | 'open' | 'setup_failed' | 'submitted' | 'passed' | 'skipped'
export type TaskView = {
  id: string; title: string; status: TaskStatus; kind: 'check' | 'quiz' | 'review'; points: number; awarded: number
  quiz_prompt?: string; has_setup: boolean; hints_total: number; hints_revealed: number; next_hint_cost: number; review?: Feedback
}
export type LabState = 'pending_approval' | 'provisioning' | 'ready' | 'destroying' | 'destroyed' | 'failed' | 'rejected' | 'expired' | 'asleep' | 'waking'
export type Tier = 'auto' | 'approver' | 'leader' | 'admin'
export type LabView = {
  slept_as?: 'hibernated' | 'stopped'; slept_at?: string; woke_at?: string; workspace_warning?: boolean
  id: string; state: LabState; error?: string; runtime: string; team: string; training: string; module: string
  terminals: Terminal[]; open_terminals?: string[]; task_order: string; tasks: TaskView[]; server_now: string; ends_at?: string
  limit_reason?: string; end_reason?: string; idle_deadline?: string; idle_warning_s: number; idle_timeout_s: number
  can_extend: boolean; extension_pending: boolean; self_reported: boolean; lab_review?: Feedback; complete: boolean; score: number; max_score: number
  estimate_usd: number; tier: Tier; over_cap: boolean; escalate_at?: string; decided_by?: string; decision_note?: string
  log?: string[]; cluster_context?: string; health?: Health; cap_reason?: '' | 'team' | 'account'; usage?: LabUsage
  web?: { name: string }[] // web apps the lab declares; each opens in its own tab
}
export type TaskDetail = TaskView & { instructions: string; hints: string[] | null; setup_error?: string }
export type CheckResult = { passed: boolean; output: string; timed_out: boolean; awarded: number; lab: LabView }
export type HintResult = { index: number; text: string; cost: number; lab: LabView }
export type ModuleLab = { title: string; runtime: string; runtime_ready: boolean; runtime_message?: string; lab: LabView | null
  estimate_usd: number; estimate_breakdown?: EstimateBreakdown | null; needs_approval: boolean; blocked?: string; contexts?: KubeContext[]; cluster_wide?: boolean; capacity?: CapacityView }
/** An aws lab's planned resources priced line by line; `note` is the server's words ("free", "declared", "usage not stated"…). */
export type EstimateBreakdown = { hourly_usd: number; lines: { address: string; type: string; hourly_usd: number; usage_hourly_usd: number; note?: string }[] }
/** `hosted`: Crucible's own cluster (a private vCluster per lab), no agent needed. */
export type KubeContext = { name: string; server: string; hosted?: boolean }
export type ReleaseStatus = 'healthy' | 'progressing' | 'failing'
export type Health = { releases: { name: string; status: ReleaseStatus; unready: string[] }[] }

export type NotificationPrefs = { email_enabled: boolean; kinds: { kind: string; label: string; muted: boolean }[] }

export type Spend = { spent_usd: number; committed_usd: number; actual_usd: number; budget_usd: number; cap_usd: number }
export type ScheduleInfo = { name: string; text: string; open: boolean; closes_at?: string; next_open?: string }
export type RecentLab = { module: string; state: LabState; end_reason?: string; estimate_usd: number; created_at: string }
export type Approval = {
  id: string; requester: string; requester_name: string; team: string; training: string; module: string; lab_title: string
  runtime: string; hourly_usd: number; estimate_usd: number; ttl_s: number; tier: Tier; over_cap: boolean
  requested_at: string; escalate_at?: string; team_spend: Spend; program_spend: Spend; recent: RecentLab[]; schedule: ScheduleInfo
  kind: 'request' | 'extension'; extend_until?: string; requester_smith?: SmithRef
  cap_reason?: '' | 'team' | 'account'; account_usd?: number; account_limit_usd?: number; capacity?: CapacityView
}
/** Kubernetes quantity strings ("1500m", "3Gi"). */
export type ResourcesView = { cpu: string; memory: string; cpu_limit: string; memory_limit: string; storage: string; pods: string }
export type ResourcePair = { cpu_milli: number; memory_bytes: number }
export type Capacity = { allocatable: ResourcePair; labs: ResourcePair; crucible: ResourcePair; system: ResourcePair; free: ResourcePair; hosted_running: number; hosted_max: number; namespace_running: number; namespace_max: number }
export type Isolation = 'vcluster' | 'namespace'
export type CapacityView = { isolation: Isolation; requested: ResourcesView; ceiling: ResourcesView; cluster?: Capacity; fits: boolean; above_default: boolean; over_ceiling: boolean }
export type KillSwitch = { enabled: boolean; changed_by?: string; changed_at?: string }
export type AuditEntry = { at: string; actor: string; action: string; target: string; detail: Record<string, unknown>; commit_sha?: string }
export type TrainingStatus = { id: string; repo: string; ref: string; path: string; head: string; problems: string[] }
export type PlatformView = {
  platform_error?: string; synced_at: string
  cost_tiers: { auto_approve_usd: number; tier1_usd: number; tier2_usd: number } | null
  escalation_hours: number; schedules: Record<string, string>; admins: string[]; trainings: TrainingStatus[]; audit: AuditEntry[]
  pending_edits: number; attention: AttentionLab[]; programs: ProgramPin[]
}
export type AttentionLab = { id: string; trainee: string; team: string; training: string; module: string; state: string; error?: string; since: string; cluster_context?: string }
export type ProgramPin = { team: string; training: string; running: string; head: string; pinned_ref?: string }

export type SubmissionType = 'text' | 'upload' | 'signoff' | 'review' | 'self_reported'
export type SubmissionFile = { name: string; size: number }
export type Feedback = {
  id: number; status: 'pending' | 'scored' | 'returned'; answer: string; files: SubmissionFile[] | null
  points: number; max_points: number; feedback: string; scored_by?: string
}
export type Submission = {
  id: number; trainee: string; trainee_name: string; team: string; training: string; module: string
  kind: 'question' | 'task' | 'lab'; item: string; lab_id?: string; type: SubmissionType; prompt: string; rubric: string
  max_points: number; answer: string; files: SubmissionFile[]; status: Feedback['status']; points: number
  feedback: string; scored_by?: string; scored_at?: string; created_at: string; trainee_smith?: SmithRef
}
export type CheckRun = { lab_id: string; at: string; exit_code: number; output: string; answer?: string; self_reported: boolean }
export type TaskEvidence = {
  id: string; title: string; kind: 'check' | 'quiz' | 'review'; status: string; points: number; awarded: number
  hints_used: number; hint_cost: number; checks: CheckRun[]
}
export type TranscriptInfo = { id: number; lab_id: string; terminal: string; bytes: number; truncated: boolean; started_at: string; ended_at: string }
export type LabEvidence = { runtime: string; self_reported: boolean; tasks: TaskEvidence[]; transcripts: TranscriptInfo[] }
export type AnvilDetail = { submission: Submission; history: Submission[]; lab?: LabEvidence }
export type SignOff = { team: string; training: string; module: string; question: string; prompt: string; points: number; trainee: string; trainee_name: string; trainee_smith?: SmithRef }

export type LedgerLab = {
  id: string; team: string; training: string; module: string; requester: string; runtime: string; state: LabState
  hourly_usd: number; estimate_usd: number; cost_usd: number; metered_usd?: number; actual_usd?: number; settled: boolean; created_at: string; ends_at?: string
}
export type Finding = { source: 'destroy' | 'reaper' | 'trail'; lab_id: string; arn: string; action: 'deleted' | 'failed' | 'reported'; detail: string; first_at: string; last_at: string }
export type Accuracy = { labs: number; estimate_usd: number; actual_usd: number }
export type Ledger = {
  month: string; aws: boolean; actuals_as_of?: string; actuals_stale: boolean; no_billing_export?: boolean; reaper_stale: boolean; reaper_error?: string; actuals_error?: string; reaped_at?: string; can_refresh: boolean
  prices_as_of?: string; prices_stale: boolean; prices_error?: string
  teams: { id: string; name: string; spend: Spend; programs: { training: string; spend: Spend }[] }[]
  daily: { day: string; estimate_usd: number; actual_usd: number }[]
  running: LedgerLab[]; labs: LedgerLab[]; top_spenders: { requester: string; team: string; usd: number }[]
  accuracy: Accuracy; findings?: Finding[]; account?: AccountBlock
}
export type UsageInterval = { from: string; to: string; hourly_usd: number }
export type UnbilledLab = { id: string; team: string; training: string; module: string; requester: string; hourly_usd: number
  intervals: UsageInterval[]; own_mark?: string; unbilled_usd: number }
export type UnbilledWindow = { from: string; to: string; slept_from?: string; slept_to?: string; account_mark?: string
  /** the last read of the bill: no lab is counted from later; before any read, no mark counts */
  read_at?: string
  labs: UnbilledLab[]; unbilled_usd: number }
/** The Ledger's account line (admins and approvers with AWS labs on): the bill, Crucible's meter on top, reserved, the limit (0 = none). */
export type AccountBlock = { billed_usd: number; read_at?: string; unbilled_usd: number; reserved_usd: number; limit_usd: number
  source: '' | 'budget' | 'cost_explorer'; stale: boolean; error?: string; refresh_after?: string; can_mark: boolean; window: UnbilledWindow }

export type SmithRef = { level: number; title: string }
export type Sword = { training: string; title: string; level: number; rank: string; percent: number; next: { name: string; at: number } | null }
export type Forge = {
  smith: { xp: number; level: number; title: string; next: { title: string; at: number } | null }
  swords: Sword[]
  badges: { training: string; title: string; earned_at: string }[]
  sword_ladder: { name: string; at: number }[]
  smith_ladder: { title: string; at: number }[]
  rank_up: { smith: SmithRef | null; swords: { training: string; title: string; level: number; rank: string }[] }
}
export type Heat = 'cold' | 'glowing' | 'forged'
export type JourneyCell = { module: string; title: string; heat: Heat }
export type JourneyFlag = { kind: 'failed_checks' | 'final_hint' | 'inactive' | 'returned_twice' | 'not_started'; module?: string; item?: string; detail: string; at?: string }
export type JourneyRow = { email: string; name: string; avatar?: string; team: string; training: string; title: string; percent: number; cells: JourneyCell[]; flags: JourneyFlag[]; last_active?: string; smith?: SmithRef; sword?: { level: number; rank: string }
  cluster_labs?: { module: string; context: string; health?: Health }[] }
export type EditOp = { op: 'put'; path: string; content: string } | { op: 'rename'; from: string; to: string } | { op: 'delete'; path: string }
export type FileEntry = { path: string; size: number; editable: boolean; reason?: string }
export type EditStatus = 'pending' | 'merged' | 'rejected' | 'withdrawn' | 'stale'
export type ContentEdit = {
  id: number; training: string; title: string; author: string; base_sha: string; head_sha?: string; branch: string; status: EditStatus
  reviewer?: string; note?: string; merge_sha?: string; created_at: string; decided_at?: string; ops?: EditOp[]; diff?: string
  can_review: boolean; can_withdraw: boolean; author_smith?: SmithRef; reviewer_smith?: SmithRef
}

export type CatalogEntry = { id: string; title: string; description: string; estimated_hours: number; modules: number; enrolled: { id: string; name: string }[]; available: boolean; owner?: string }
export type MyLab = { id: string; team: string; training: string; module: string; title: string; runtime: string; state: LabState; created_at: string; ends_at?: string; link: string }
export type AdminSettings = {
  version: number; default_theme: string; cost_tiers: { auto_approve_usd: number; tier1_usd: number; tier2_usd: number } | null
  escalation_hours: number; account_monthly_limit_usd: number
  ranks: { ingot: number; tempered: number; blade: number; sword: number; masterwork: number }
  smith: { apprentice: number; journeyman: number; smith: number; master_smith: number; grandmaster: number }
}
export type Schedule = { timezone: string; windows: { days: string[]; start: string; end: string }[] }

export type DraftState = 'editing' | 'in_review' | 'returned' | 'merged'
export type DraftInfo = { id: number; training: string; title: string; base_sha: string; head_sha: string; ops: EditOp[]; updated_at: string; edit_id?: number; state: DraftState }
export type Conflict = { path: string; base: string; head: string; head_missing: boolean; mine: string; op: EditOp }
export type Problem = { file: string; line: number; msg: string }
export type BlockField = { name: string; type: string; required?: boolean; enum?: string[]; default?: string; description: string; min?: number; max?: number }
export type BlockInfo = { id: string; group: string; title: string; summary: string; doc?: string; file_kind: string; fields: BlockField[]; example: string; git_only?: boolean }

// A connected repository: where training content comes from. The credential is never sent to the browser; has_secret
// says only that one is set.
export type Repo = {
  id: number; url: string; auth: 'none' | 'token' | 'ssh'; username: string; has_secret: boolean; public_key: string
  status: 'unknown' | 'ok' | 'failed'; can_write: boolean | null; last_error: string
  checked_at: string | null; version: number; trainings: string[]
}
export type ReposView = { repos: Repo[]; can_keep_secrets: boolean }

/** A ready hosted lab's use of Crucible's cluster (Kubernetes quantity strings); `live` is null when the cluster has no metrics. */
export type LabUsage = {
  isolation: Isolation; reserved: ResourcesView
  requested: { cpu: string; memory: string; pods: string; storage: string }
  live: { cpu: string; memory: string } | null; share: { cpu_percent: number; memory_percent: number }
}
/** A row of GET /api/labs/hosted; null means unknown. */
export type HostedLab = {
  id: string; title: string; user: string; isolation: Isolation
  reserved: { cpu: string; memory: string } | null; requested: { cpu: string; memory: string } | null; live: { cpu: string; memory: string } | null
}
