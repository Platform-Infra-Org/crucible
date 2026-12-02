package labs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"crucible/internal/apperr"
	"crucible/internal/audit"
	"crucible/internal/auth"
	"crucible/internal/config"
	"crucible/internal/content"
	"crucible/internal/gitsync"
	"crucible/internal/notify"
	"crucible/internal/rbac"
	"crucible/internal/smith"
)

// Spend is month-to-date lab spend for a team or one program: estimates, with billed actuals swapped in for
// labs whose actual cost has settled (spec §9.3).
type Spend struct {
	SpentUSD     float64 `json:"spent_usd"`     // per lab: settled actual, else metered (aws), else hourly estimate × time run
	CommittedUSD float64 `json:"committed_usd"` // spent + the rest of every lab still starting or running, to its end (a ready lab: its spend so far + hourly estimate × time left)
	ActualUSD    float64 `json:"actual_usd"`    // the part of spent that comes from settled actuals
	BudgetUSD    float64 `json:"budget_usd"`    // 0 = no budget
	CapUSD       float64 `json:"cap_usd"`       // 0 = no hard cap
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// labCostSQL selects lab_instances (alias l) with four more columns: metered (the list-price spend of what the lab's
// Terraform state held, NULL when never metered), actual (billed total, NULL when never
// reported), settled (use the actual instead of the estimate: a positive total, and both the last successful
// ingestion and the newest actuals row came 48 h or more after the lab ended, so the billing export has caught up; a $0 or
// stale row keeps the estimate) and est_spent (metered when it was metered; else hourly estimate × time run). $1 is now.
// Conservative on purpose: a lab the export never reported keeps its estimate (tags not activated != free).
const labCostSQL = `SELECT l.*, m.usd AS metered, a.usd AS actual,
	coalesce(a.usd > 0 AND a.updated_at >= l.destroyed_at + interval '48 hours'
		AND (SELECT ingest_ok_at FROM aws_ops) >= l.destroyed_at + interval '48 hours', false) AS settled,
	coalesce(m.usd, CASE WHEN l.ready_at IS NULL THEN 0
		ELSE l.hourly_usd * extract(epoch FROM least(coalesce(l.destroyed_at, $1), $1) - l.ready_at)::float8 / 3600 END) AS est_spent
	FROM lab_instances l
	LEFT JOIN (SELECT lab_id, sum(usd)::float8 AS usd, max(updated_at) AS updated_at FROM cost_actuals GROUP BY lab_id) a ON a.lab_id = l.id
	LEFT JOIN (SELECT lab_id, sum((hourly_usd + usage_hourly_usd)
		* extract(epoch FROM least(coalesce(ended_at, $1), $1) - least(started_at, $1))::float8 / 3600) AS usd
		FROM lab_resources GROUP BY lab_id) m ON m.lab_id = l.id`

// spend sums this calendar month (UTC) for a team, or one program when training != "".
// ponytail: a lab counts in the month it was requested; one running across midnight on the 1st stays in the old month.
func (s *Service) spend(ctx context.Context, p *config.Platform, team, training string) (Spend, error) {
	now := s.Now()
	var sp Spend
	err := s.DB.QueryRow(ctx, `WITH labs AS (`+labCostSQL+`
		WHERE l.team = $2 AND ($3 = '' OR l.training = $3) AND l.created_at >= $4)
		SELECT
			coalesce(sum(CASE WHEN settled THEN actual ELSE est_spent END), 0),
			coalesce(sum(CASE
				WHEN settled THEN actual
				WHEN state = 'provisioning' THEN estimate_usd
				WHEN state IN ('ready', 'asleep', 'waking') THEN est_spent + hourly_usd * extract(epoch FROM greatest(ends_at - $1, interval '0'))::float8 / 3600
				ELSE est_spent END), 0),
			coalesce(sum(CASE WHEN settled THEN actual ELSE 0 END), 0)
		FROM labs`, now, team, training, monthStart(now)).Scan(&sp.SpentUSD, &sp.CommittedUSD, &sp.ActualUSD)
	if err != nil {
		return sp, err
	}
	if t := p.Teams[team]; t != nil {
		if training == "" {
			sp.BudgetUSD, sp.CapUSD = t.Budget.MonthlyUSD, t.Budget.HardCapUSD
		} else if pr := t.Programs[training]; pr != nil {
			sp.BudgetUSD, sp.CapUSD = pr.BudgetUSDMonth, pr.BudgetUSDMonth
		}
	}
	return sp, nil
}

type RecentLab struct {
	Module      string    `json:"module"`
	State       State     `json:"state"`
	EndReason   string    `json:"end_reason,omitempty"`
	EstimateUSD float64   `json:"estimate_usd"`
	CreatedAt   time.Time `json:"created_at"`
}

type ScheduleInfo struct {
	Name     string     `json:"name"` // "" = any time
	Text     string     `json:"text"`
	Open     bool       `json:"open"`
	ClosesAt *time.Time `json:"closes_at,omitempty"`
	NextOpen *time.Time `json:"next_open,omitempty"`
}

// Approval is one pending request with what an approver needs to decide (spec §9.1.3).
type Approval struct {
	ID              string        `json:"id"`
	Requester       string        `json:"requester"`
	RequesterName   string        `json:"requester_name"`
	RequesterSmith  smith.Ref     `json:"requester_smith"`
	Team            string        `json:"team"`
	Training        string        `json:"training"`
	Module          string        `json:"module"`
	LabTitle        string        `json:"lab_title"`
	Runtime         string        `json:"runtime"`
	HourlyUSD       float64       `json:"hourly_usd"`
	EstimateUSD     float64       `json:"estimate_usd"`
	TTLS            int           `json:"ttl_s"`
	Tier            string        `json:"tier"`
	OverCap         bool          `json:"over_cap"`
	CapReason       string        `json:"cap_reason,omitempty"`        // team | account
	AccountUSD      float64       `json:"account_usd,omitempty"`       // cap_reason account: billed + not yet billed + reserved
	AccountLimitUSD float64       `json:"account_limit_usd,omitempty"` // cap_reason account: the account's monthly limit
	RequestedAt     time.Time     `json:"requested_at"`
	EscalateAt      *time.Time    `json:"escalate_at,omitempty"`
	TeamSpend       Spend         `json:"team_spend"`
	ProgramSpend    Spend         `json:"program_spend"`
	Recent          []RecentLab   `json:"recent"`
	Schedule        ScheduleInfo  `json:"schedule"`
	Kind            string        `json:"kind"` // request | extension (spec §8.6)
	ExtendUntil     *time.Time    `json:"extend_until,omitempty"`
	Capacity        *CapacityView `json:"capacity,omitempty"` // a request for a lab on Crucible's cluster: its size and the room there
}

func scheduleInfo(p *config.Platform, team, training string, now time.Time) ScheduleInfo {
	sc := p.ProgramSchedule(team, training)
	info := ScheduleInfo{Text: sc.String(), Open: sc.Open(now)}
	if t := p.Teams[team]; t != nil && t.Programs[training] != nil {
		info.Name = t.Programs[training].Schedule
		if t.Programs[training].Inline != nil {
			info.Name = "inline" // windows written in the program file itself
		}
	}
	if end := sc.End(now); !end.IsZero() {
		info.ClosesAt = &end
	}
	if !info.Open {
		if n := sc.NextOpen(now); !n.IsZero() {
			info.NextOpen = &n
		}
	}
	return info
}

func (s *Service) requester(ctx context.Context, userID int64) (email, name string, err error) {
	err = s.DB.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1`, userID).Scan(&email, &name)
	return
}

// labTitle is the lab's module title in the content version it runs, or the module id when that can't be loaded.
func (s *Service) labTitle(ctx context.Context, inst *Instance) string {
	if t := s.trainingOf(ctx, inst); t != nil {
		if m := t.Module(inst.Module); m != nil && m.Title != "" {
			return m.Title
		}
	}
	return inst.Module
}

func labLink(inst *Instance) string {
	return fmt.Sprintf("/p/%s/%s/m/%s/lab", inst.Team, inst.Training, inst.Module)
}

// notifyRequest tells the people at the request's current tier (and the team channel) that it waits for them.
func (s *Service) notifyRequest(ctx context.Context, p *config.Platform, inst *Instance, requester string, kind notify.Kind) {
	verb := "is waiting for approval"
	if kind == notify.LabEscalated {
		verb = "was escalated: nobody answered in time"
	}
	s.notify(ctx, notify.Event{Kind: kind, To: rbac.Checker{P: p}.TierApprovers(inst.Tier, inst.Team, inst.Training, requester),
		Team:    inst.Team,
		Subject: fmt.Sprintf("Lab request from %s (%s, est. $%.2f)", requester, inst.Training, inst.EstimateUSD),
		Text: fmt.Sprintf("%s requested the %s lab in %s/%s, estimated at $%.2f. It %s.",
			requester, s.labTitle(ctx, inst), inst.Team, inst.Training, inst.EstimateUSD, verb),
		Link: "/approvals"})
}

func (s *Service) platform() (*gitsync.State, error) {
	st := s.Learn.State()
	if st == nil || st.Platform == nil {
		return nil, apperr.Wrap(apperr.Unavailable, "content is still syncing, try again in a moment")
	}
	return st, nil
}

// Approvals lists the pending requests the user may decide, oldest first, then the pending extensions.
func (s *Service) Approvals(ctx context.Context, u *auth.User) ([]Approval, error) {
	st, err := s.platform()
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT `+instCols+` FROM lab_instances WHERE state = 'pending_approval' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	pending, err := collectInst(rows)
	if err != nil {
		return nil, err
	}
	c := rbac.Checker{P: st.Platform}
	out := []Approval{}
	for _, inst := range pending {
		email, name, err := s.requester(ctx, inst.UserID)
		if err != nil {
			return nil, err
		}
		if !c.MayApprove(u.Email, email, inst.Team, inst.Training, inst.EstimateUSD, inst.OverCap) {
			continue
		}
		a, err := s.approval(ctx, st, inst, email, name)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	rows, err = s.DB.Query(ctx, `SELECT `+instCols+` FROM lab_instances WHERE state IN ('ready', 'asleep') AND ext_until IS NOT NULL ORDER BY ext_requested_at`)
	if err != nil {
		return nil, err
	}
	exts, err := collectInst(rows)
	if err != nil {
		return nil, err
	}
	for _, inst := range exts {
		email, name, err := s.requester(ctx, inst.UserID)
		if err != nil {
			return nil, err
		}
		capped, err := s.overCap(ctx, st.Platform, inst.Team, inst.Training, inst.ExtEstimateUSD-inst.EstimateUSD)
		if err != nil {
			return nil, err
		}
		over := capped != ""
		if !c.MayApprove(u.Email, email, inst.Team, inst.Training, inst.ExtEstimateUSD, over) {
			continue
		}
		a, err := s.approval(ctx, st, inst, email, name)
		if err != nil {
			return nil, err
		}
		a.Kind, a.ExtendUntil, a.EstimateUSD, a.Tier, a.OverCap, a.CapReason, a.EscalateAt = "extension", inst.ExtUntil, inst.ExtEstimateUSD, inst.ExtTier, over, capped, nil
		a.RequestedAt = *inst.ExtRequestedAt
		out = append(out, *a)
	}
	if slices.ContainsFunc(out, func(a Approval) bool { return a.CapReason == "account" }) {
		t, err := s.accountTotals(ctx, st.Platform)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].CapReason == "account" {
				out[i].AccountUSD, out[i].AccountLimitUSD = t.TotalUSD(), t.LimitUSD
			}
		}
	}
	emails := make([]string, len(out))
	for i, a := range out {
		emails[i] = a.Requester
	}
	refs, err := smith.Lookup(ctx, s.DB, emails)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].RequesterSmith = refs.Of(out[i].Requester)
	}
	return out, nil
}

// DecideExtension approves or rejects a pending extension (spec §8.6). Who may decide follows the new estimate, as
// for a request; past the hard cap only an admin may, and that override is audited. Approval moves ends_at to the
// requested end, clamped by the schedule window; the kill switch blocks it. Rejection keeps the end, and the lab's
// one extension stays used.
func (s *Service) DecideExtension(ctx context.Context, u *auth.User, labID string, approve bool, note string) error {
	st, err := s.platform()
	if err != nil {
		return err
	}
	p := st.Platform
	inst, err := scanInst(s.DB.QueryRow(ctx, `SELECT `+instCols+` FROM lab_instances WHERE id = $1`, labID))
	if err != nil {
		return err
	}
	if (inst.State != Ready && inst.State != Asleep) || inst.ExtUntil == nil || inst.EndsAt == nil {
		return apperr.Wrap(apperr.Conflict, "there is no extension waiting on this lab")
	}
	email, _, err := s.requester(ctx, inst.UserID)
	if err != nil {
		return err
	}
	if len(note) > 500 {
		note = note[:500]
	}
	note = strings.TrimSpace(cleanText(note))
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	// serialize the cap check + approval per team, as Decide does, so two approvals can't both fit under one cap
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, inst.Team); err != nil {
		return err
	}
	if err := s.lockAccount(ctx, tx, p); err != nil {
		return err
	}
	capped, err := s.overCap(ctx, p, inst.Team, inst.Training, inst.ExtEstimateUSD-inst.EstimateUSD)
	if err != nil {
		return err
	}
	over := capped != ""
	if !(rbac.Checker{P: p}).MayApprove(u.Email, email, inst.Team, inst.Training, inst.ExtEstimateUSD, over) {
		return apperr.Wrap(apperr.Forbidden, "you can't decide this extension")
	}
	end, reason := *inst.ExtUntil, "ttl"
	q := `UPDATE lab_instances SET ext_until = NULL, ext_requested_at = NULL, ext_tier = '' WHERE id = $1 AND state IN ('ready', 'asleep') AND ext_until IS NOT NULL`
	args := []any{inst.ID}
	closed := false
	if approve {
		if tp := p.Teams[inst.Team]; tp == nil || tp.Programs[inst.Training] == nil || !slices.Contains(tp.Programs[inst.Training].Enrolled, strings.ToLower(email)) {
			return apperr.Wrap(apperr.Conflict, "This person is no longer enrolled in the program.")
		}
		var paused bool // FOR SHARE: a pause and this approval can't interleave (see Decide)
		if err := tx.QueryRow(ctx, `SELECT enabled FROM kill_switch FOR SHARE`).Scan(&paused); err != nil {
			return err
		} else if paused {
			return apperr.Wrap(apperr.Conflict, "Labs are paused by an admin.")
		}
		// <= : the request may already end exactly at the window's close; the lab still ends for the schedule
		if lim := s.scheduleLimit(inst, s.Now()); !lim.At.IsZero() && !lim.At.After(end) {
			end, reason = lim.At, lim.Reason
		}
		if closed = !end.After(*inst.EndsAt); !closed {
			q = `UPDATE lab_instances SET ends_at = $2, limit_reason = $3, estimate_usd = $4,
				ext_until = NULL, ext_requested_at = NULL, ext_tier = '' WHERE id = $1 AND state IN ('ready', 'asleep') AND ext_until IS NOT NULL`
			args = append(args, end, reason, inst.EstimateUSD+inst.HourlyUSD*end.Sub(*inst.EndsAt).Hours())
		}
	}
	tag, err := tx.Exec(ctx, q, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.Wrap(apperr.Conflict, "this extension was already decided")
	}
	action := "lab.extension.reject"
	switch {
	case closed:
		action = "lab.extension.closed"
	case approve:
		action = "lab.extension.approve"
	}
	if err := audit.Log(ctx, tx, u.Email, action, inst.ID, map[string]any{"requester": email, "team": inst.Team, "training": inst.Training,
		"until": end, "estimate_usd": inst.ExtEstimateUSD, "over_cap": over, "note": note}, ""); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if closed {
		s.event(ctx, inst.ID, "extension_closed", "the schedule window closes first")
		s.notify(ctx, notify.Event{Kind: notify.LabRejected, To: []string{email}, Subject: fmt.Sprintf("Your %s lab extension was closed", inst.Training),
			Text: "The schedule window closes before your extension would start, so the request was closed. Your lab keeps its current end.",
			Link: labLink(inst)})
		return apperr.Wrap(apperr.Conflict, "the schedule window closes before this extension would start; the request was closed")
	}
	kind, verb, text := notify.LabRejected, "not approved", "Your lab extension was not approved."
	if approve {
		kind, verb, text = notify.LabApproved, "approved", "Your lab extension was approved: the lab now ends at "+end.UTC().Format("15:04 UTC")+"."
		s.event(ctx, inst.ID, "extended", end.Sub(*inst.EndsAt).String())
	} else {
		s.event(ctx, inst.ID, "extension_rejected", strings.ToLower(u.Email)+": "+note)
	}
	if note != "" {
		text += " Note: " + note
	}
	s.notify(ctx, notify.Event{Kind: kind, To: []string{email}, Subject: fmt.Sprintf("Your %s lab extension was %s", inst.Training, verb),
		Text: text, Link: labLink(inst)})
	return nil
}

func (s *Service) approval(ctx context.Context, st *gitsync.State, inst *Instance, email, name string) (*Approval, error) {
	a := &Approval{ID: inst.ID, Requester: email, RequesterName: name, Team: inst.Team, Training: inst.Training,
		Module: inst.Module, LabTitle: inst.Module, Runtime: inst.Runtime, HourlyUSD: inst.HourlyUSD, EstimateUSD: inst.EstimateUSD,
		TTLS: int(inst.TTL.Seconds()), Tier: inst.Tier, OverCap: inst.OverCap, CapReason: inst.CapReason, RequestedAt: inst.CreatedAt, EscalateAt: inst.EscalateAt,
		Schedule: scheduleInfo(st.Platform, inst.Team, inst.Training, s.Now()), Kind: "request"}
	var err error
	if t := st.Training(inst.Training, inst.SHA); t != nil {
		if m := t.Module(inst.Module); m != nil {
			a.LabTitle = m.Title
			if cl, ok := s.Runners["cluster"].(ClusterLabRunner); ok && cl.Hosted != nil && isHosted(inst) && inst.State == PendingApproval && m.Lab != nil {
				if a.Capacity, err = s.capacityView(ctx, cl, m.Lab, true); err != nil {
					s.Log.Warn("reading Crucible's cluster for a request failed", "lab", inst.ID, "err", err) // the card goes without it
				}
			}
		}
	}
	if a.TeamSpend, err = s.spend(ctx, st.Platform, inst.Team, ""); err != nil {
		return nil, err
	}
	if a.ProgramSpend, err = s.spend(ctx, st.Platform, inst.Team, inst.Training); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT module, state, end_reason, estimate_usd, created_at FROM lab_instances
		WHERE user_id = $1 AND id <> $2 ORDER BY created_at DESC LIMIT 5`, inst.UserID, inst.ID)
	if err != nil {
		return nil, err
	}
	if a.Recent, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RecentLab]); err != nil {
		return nil, err
	}
	if a.Recent == nil {
		a.Recent = []RecentLab{}
	}
	return a, nil
}

// Decide approves (provisioning starts at once) or rejects a pending request.
func (s *Service) Decide(ctx context.Context, u *auth.User, labID string, approve bool, note string) (State, error) {
	st, err := s.platform()
	if err != nil {
		return "", err
	}
	p := st.Platform
	inst, err := scanInst(s.DB.QueryRow(ctx, `SELECT `+instCols+` FROM lab_instances WHERE id = $1`, labID))
	if err != nil {
		return "", err
	}
	email, _, err := s.requester(ctx, inst.UserID)
	if err != nil {
		return "", err
	}
	if !(rbac.Checker{P: p}).MayApprove(u.Email, email, inst.Team, inst.Training, inst.EstimateUSD, inst.OverCap) {
		return "", apperr.Wrap(apperr.Forbidden, "you can't decide this request")
	}
	if inst.State != PendingApproval {
		return "", apperr.Wrap(apperr.Conflict, "this request was already decided")
	}
	if len(note) > 500 {
		note = note[:500]
	}
	note = strings.TrimSpace(cleanText(note))
	next := Rejected
	var lab *content.Lab
	now := s.Now()
	// the decision and its audit entry commit together: no unaudited approvals
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if approve {
		// serialize cap re-check + approve per team so two approvals can't both fit under one cap
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, inst.Team); err != nil {
			return "", err
		}
		if err := s.lockAccount(ctx, tx, p); err != nil {
			return "", err
		}
		if sc := p.ProgramSchedule(inst.Team, inst.Training); !sc.Open(s.Now()) {
			return "", apperr.Wrap(apperr.Conflict, "The program's schedule window is closed; approve it when it opens.")
		}
		if tp := p.Teams[inst.Team]; tp == nil || tp.Programs[inst.Training] == nil || !slices.Contains(tp.Programs[inst.Training].Enrolled, strings.ToLower(email)) {
			return "", apperr.Wrap(apperr.Conflict, "This person is no longer enrolled in the program.")
		}
		// FOR SHARE conflicts with SetKillSwitch's FOR UPDATE, so a pause and this approval can't interleave
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT enabled FROM kill_switch FOR SHARE`).Scan(&paused); err != nil {
			return "", err
		} else if paused {
			return "", apperr.Wrap(apperr.Conflict, "Labs are paused by an admin.")
		}
		if b, err := ReadBedtime(ctx, s.DB); err != nil {
			return "", err
		} else if b != nil {
			return "", apperr.Wrap(apperr.Conflict, bankingMsg)
		}
		if !inst.OverCap && inst.EstimateUSD > 0 {
			capped, err := s.overCap(ctx, p, inst.Team, inst.Training, inst.EstimateUSD)
			if err != nil {
				return "", err
			}
			if capped != "" {
				tag, err := s.DB.Exec(ctx, `UPDATE lab_instances SET over_cap = true, cap_reason = $3, tier = 'admin', escalate_at = $2
					WHERE id = $1 AND state = 'pending_approval'`, inst.ID, escalateAt(p, inst.Team, inst.Training, now), capped)
				if err != nil {
					return "", err
				}
				if tag.RowsAffected() == 0 {
					return "", apperr.Wrap(apperr.Conflict, "this request was already decided")
				}
				if !(rbac.Checker{P: p}).IsAdmin(u.Email) {
					inst.Tier = string(rbac.TierAdmin)
					s.notifyRequest(ctx, p, inst, email, notify.LabPending)
					if capped == "account" {
						return "", apperr.Wrap(apperr.Conflict, "approving this would now pass the account's monthly limit, so it has been passed to an admin")
					}
					return "", apperr.Wrap(apperr.Conflict, "approving this would now pass a budget cap, so it has been passed to an admin")
				}
				inst.OverCap, inst.CapReason = true, capped // an admin approving it now is an audited override
			}
		}
		if lab, _, err = s.labContent(ctx, inst); err != nil {
			return "", err
		}
		if _, err := s.runner(inst.Runtime); err != nil {
			return "", err // stays pending: nothing can provision it
		}
		if cl, ok := s.Runners[inst.Runtime].(ClusterLabRunner); ok && cl.Hosted != nil && isHosted(inst) {
			full, n, err := hostedSlot(ctx, tx, cl.maxHosted()) // held until the approval commits
			if err != nil {
				return "", err
			}
			if full {
				return "", apperr.Wrap(apperr.Conflict, fmt.Sprintf("Crucible's cluster is full right now (%d labs running). Approve it again when a lab ends.", n))
			}
		}
		next = Provisioning
	}
	action := "lab.reject"
	if approve {
		action = "lab.approve"
		if inst.OverCap {
			action = "lab.budget_override"
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE lab_instances SET state = $2, decided_by = $3, decided_at = $4, decision_note = $5,
		destroyed_at = CASE WHEN $2 = 'rejected' THEN $4::timestamptz END
		WHERE id = $1 AND state = 'pending_approval'`, inst.ID, string(next), strings.ToLower(u.Email), now, note)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", apperr.Wrap(apperr.Conflict, "this request was already decided")
	}
	detail := map[string]any{"requester": email, "team": inst.Team, "training": inst.Training, "module": inst.Module,
		"estimate_usd": inst.EstimateUSD, "note": note}
	if action == "lab.budget_override" {
		detail["cap_reason"] = inst.CapReason // team | account
	}
	if err := audit.Log(ctx, tx, u.Email, action, inst.ID, detail, ""); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	verb, kind := "rejected", notify.LabRejected
	if approve {
		verb, kind = "approved", notify.LabApproved
	}
	s.event(ctx, inst.ID, verb, strings.ToLower(u.Email)+": "+note)
	text := fmt.Sprintf("%s %s your request for the %s lab (%s/%s).", u.Email, verb, inst.Module, inst.Team, inst.Training)
	if note != "" {
		text += " Note: " + note
	}
	s.notify(ctx, notify.Event{Kind: kind, To: []string{email}, Subject: fmt.Sprintf("Your %s lab request was %s", inst.Training, verb),
		Text: text, Link: labLink(inst)})
	if approve {
		inst.State = Provisioning
		go s.provision(context.WithoutCancel(ctx), inst, lab)
	}
	return next, nil
}

// escalate moves an unanswered request one tier up (approver → leader → admin, skipping tiers with nobody but the
// requester) or, after the admin tier also timed out, expires it (spec §9.1.5). Guarded by the current tier so a
// concurrent decision or a second sweep never applies it twice.
func (s *Service) escalate(ctx context.Context, inst *Instance) {
	st, err := s.platform()
	if err != nil {
		return
	}
	p := st.Platform
	email, _, err := s.requester(ctx, inst.UserID)
	if err != nil {
		s.Log.Error("escalation: requester lookup failed", "lab", inst.ID, "err", err)
		return
	}
	now := s.Now()
	next := rbac.NextTier(inst.Tier)
	if next != "" {
		next = rbac.Checker{P: p}.Route(next, inst.Team, inst.Training, email)
	}
	if next == "" {
		tag, err := s.DB.Exec(ctx, `UPDATE lab_instances SET state = 'expired', end_reason = 'unanswered', destroyed_at = $2
			WHERE id = $1 AND state = 'pending_approval' AND tier = $3`, inst.ID, now, inst.Tier)
		if err != nil || tag.RowsAffected() == 0 {
			return
		}
		s.event(ctx, inst.ID, "expired", "nobody answered at any tier")
		s.notify(ctx, notify.Event{Kind: notify.LabRejected, To: []string{email},
			Subject: fmt.Sprintf("Your %s lab request expired", inst.Training),
			Text:    fmt.Sprintf("Nobody answered your request for the %s lab (%s/%s) in time. You can request it again.", inst.Module, inst.Team, inst.Training),
			Link:    labLink(inst)})
		return
	}
	at := escalateAt(p, inst.Team, inst.Training, now)
	tag, err := s.DB.Exec(ctx, `UPDATE lab_instances SET tier = $2, escalate_at = $3
		WHERE id = $1 AND state = 'pending_approval' AND tier = $4`, inst.ID, next, at, inst.Tier)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	s.event(ctx, inst.ID, "escalated", inst.Tier+" → "+next)
	inst.Tier = next
	s.notifyRequest(ctx, p, inst, email, notify.LabEscalated)
}
