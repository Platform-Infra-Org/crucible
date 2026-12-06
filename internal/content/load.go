package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hcljson "github.com/hashicorp/hcl/v2/json"
	"github.com/zclconf/go-cty/cty"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/resource"

	"crucible/internal/agentproto"
	"crucible/internal/pricing"
	"crucible/internal/yamlx"
)

type loader struct {
	root    string
	probs   []Problem
	tfTypes map[string]string // awsModule: managed resource type → a file declaring it
}

func (l *loader) add(path, format string, a ...any) {
	rel, err := filepath.Rel(l.root, path)
	if err != nil {
		rel = path
	}
	l.probs = append(l.probs, Problem{File: filepath.ToSlash(rel), Msg: fmt.Sprintf(format, a...)})
}

func (l *loader) read(path string, out any) bool {
	if err := yamlx.ReadFile(path, out, true); err != nil {
		l.add(path, "%v", err)
		return false
	}
	return true
}

// file checks that rel stays inside base and exists; it returns the joined path.
func (l *loader) file(base, rel, where string) (string, bool) {
	if !filepath.IsLocal(rel) {
		l.add(where, "path %q must stay inside %s", rel, filepath.Base(base))
		return "", false
	}
	p := filepath.Join(base, rel)
	if _, err := os.Stat(p); err != nil {
		l.add(p, "file not found")
		return "", false
	}
	return p, true
}

// Load parses and validates a content repo. It returns nil and the problems if anything is wrong.
func Load(dir string) (*Training, []Problem) {
	l := &loader{root: dir}
	l.noSymlinks(dir)
	tf := filepath.Join(dir, "training.yaml")
	t := &Training{Dir: dir}
	if !l.read(tf, t) {
		return nil, l.probs
	}
	if t.ID == "" {
		l.add(tf, "id is required")
	}
	if t.Title == "" {
		l.add(tf, "title is required")
	}
	if t.Progression == "" {
		t.Progression = "linear"
	}
	if t.Progression != "linear" && t.Progression != "free" {
		l.add(tf, "progression must be linear or free")
	}
	if t.EstimatedHours < 0 {
		l.add(tf, "estimated_hours must not be negative")
	}
	if len(t.ModuleIDs) == 0 {
		l.add(tf, "at least one module is required")
	}
	for i, m := range t.Maintainers {
		t.Maintainers[i] = strings.ToLower(m)
	}
	for _, id := range t.ModuleIDs {
		if !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) {
			l.add(tf, "invalid module id %q", id)
			continue
		}
		if m := l.module(filepath.Join(dir, "modules", id), id); m != nil {
			t.Modules = append(t.Modules, m)
		}
	}
	l.links(dir)
	if len(l.probs) > 0 {
		return nil, l.probs
	}
	return t, nil
}

// noSymlinks rejects any symlink in the repo: every later read follows links, so one could expose server files.
func (l *loader) noSymlinks(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			l.add(p, "%v", err)
		case p == dir:
		case d.IsDir() && d.Name() == ".git":
			return filepath.SkipDir
		case d.Type()&fs.ModeSymlink != 0:
			l.add(p, "symlinks are not allowed in content repos")
		}
		return nil
	})
}

func (l *loader) module(dir, id string) *Module {
	mf := filepath.Join(dir, "module.yaml")
	m := &Module{ID: id, Dir: dir}
	if !l.read(mf, m) {
		return nil
	}
	if m.Title == "" {
		l.add(mf, "title is required")
	}
	switch {
	case m.Completion == "":
		m.Completion = "all_items"
		if m.Threshold != 0 {
			l.add(mf, "threshold only applies to completion: score")
		}
	case m.Completion == "all_items" && m.Threshold != 0:
		l.add(mf, "threshold only applies to completion: score")
	case m.Completion == "score":
		if m.Threshold <= 0 || m.Threshold > 1 {
			l.add(mf, "completion: score needs a threshold between 0 and 1 (e.g. 0.7)")
		}
	case m.Completion != "all_items":
		l.add(mf, "completion must be all_items or score")
	}
	if _, err := os.Stat(filepath.Join(dir, "quiz.yaml")); err == nil {
		m.Quiz = l.quiz(filepath.Join(dir, "quiz.yaml"))
	}
	seen := map[string]bool{}
	for _, raw := range m.RawItems {
		if len(raw) != 1 {
			l.add(mf, "each item must have exactly one of reading, quiz, lab")
			continue
		}
		for kind, rel := range raw {
			switch kind {
			case "reading":
				p, ok := l.file(dir, rel, mf)
				if !ok {
					continue
				}
				b, _ := os.ReadFile(p)
				itemID := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
				if itemID == "quiz" || itemID == "lab" {
					l.add(mf, "reading id %q is reserved; rename %s", itemID, rel)
				}
				if seen[itemID] {
					l.add(mf, "duplicate reading id %q", itemID)
				}
				seen[itemID] = true
				m.Items = append(m.Items, Item{Kind: "reading", ID: itemID, Title: mdTitle(b, itemID), Path: p})
			case "quiz":
				if filepath.Clean(rel) != "quiz.yaml" || m.Quiz == nil {
					l.add(mf, "quiz item must point to an existing quiz.yaml")
					continue
				}
				if !hasStandaloneQuestions(m.Quiz) {
					l.add(mf, "quiz item needs at least one non-terminal question (terminal questions live in labs)")
				}
				m.Items = append(m.Items, Item{Kind: "quiz", ID: "quiz", Title: "Quiz", Path: filepath.Join(dir, "quiz.yaml")})
			case "lab":
				if filepath.Clean(rel) == "." {
					l.add(mf, "lab must be its own directory inside the module, not the module itself")
					continue
				}
				p, ok := l.file(dir, rel, mf)
				if !ok {
					continue
				}
				if m.Lab != nil {
					l.add(mf, "only one lab per module")
					continue
				}
				if m.Lab = l.lab(p, m.Quiz); m.Lab != nil {
					m.Items = append(m.Items, Item{Kind: "lab", ID: "lab", Title: "Lab", Path: p})
				}
			default:
				l.add(mf, "unknown item kind %q", kind)
			}
		}
	}
	if len(m.Items) == 0 {
		l.add(mf, "module has no items")
	}
	return m
}

func hasStandaloneQuestions(q *Quiz) bool {
	for _, x := range q.Questions {
		if x.Type != "terminal" {
			return true
		}
	}
	return false
}

func mdTitle(b []byte, fallback string) string {
	for _, line := range bytes.Split(b, []byte("\n")) {
		if s := strings.TrimSpace(string(line)); strings.HasPrefix(s, "# ") {
			return strings.TrimSpace(s[2:])
		}
	}
	return fallback
}

func (l *loader) quiz(path string) *Quiz {
	q := &Quiz{}
	if !l.read(path, q) {
		return nil
	}
	if q.PassThreshold == 0 {
		q.PassThreshold = 0.8
	}
	if q.PassThreshold < 0 || q.PassThreshold > 1 {
		l.add(path, "pass_threshold must be between 0 and 1")
	}
	if q.MaxAttempts < 0 {
		l.add(path, "max_attempts must not be negative (0 = unlimited)")
	}
	if q.Cooldown < 0 {
		l.add(path, "cooldown must not be negative")
	}
	ids := map[string]bool{}
	for i, x := range q.Questions {
		where := fmt.Sprintf("question %d (%s)", i+1, x.ID)
		bad := func(format string, a ...any) { l.add(path, where+": "+format, a...) }
		if x.ID == "" {
			bad("id is required")
		}
		if ids[x.ID] {
			bad("duplicate id")
		}
		ids[x.ID] = true
		if x.Prompt == "" {
			bad("prompt is required")
		}
		if x.Points == 0 {
			x.Points = 1
		}
		if x.Points < 0 {
			bad("points must be positive")
		}
		needAnswer := map[string]bool{"single": true, "multi": true, "exact": true, "regex": true}
		if needAnswer[x.Type] && x.Answer.Kind == 0 {
			bad("answer is required")
			continue
		}
		switch x.Type {
		case "single":
			var a int
			if len(x.Options) < 2 {
				bad("needs at least 2 options")
			} else if err := x.Answer.Decode(&a); err != nil || a < 0 || a >= len(x.Options) {
				bad("answer must be an option index (0-%d)", len(x.Options)-1)
			}
		case "multi":
			var a []int
			if len(x.Options) < 2 {
				bad("needs at least 2 options")
			} else if err := x.Answer.Decode(&a); err != nil || len(a) == 0 {
				bad("answer must be a list of option indexes")
			} else {
				for _, v := range a {
					if v < 0 || v >= len(x.Options) {
						bad("answer must be an option index (0-%d)", len(x.Options)-1)
					}
				}
			}
		case "exact":
			var s string
			if err := x.Answer.Decode(&s); err != nil || strings.TrimSpace(s) == "" {
				bad("answer must be a non-empty string")
			}
		case "regex":
			var s string
			if err := x.Answer.Decode(&s); err != nil {
				bad("answer must be a regex string")
			} else if _, err := regexp.Compile("^(?:" + s + ")$"); err != nil {
				bad("invalid regex: %v", err)
			}
		case "order":
			if len(x.Options) < 2 {
				bad("needs at least 2 options, listed in the correct order")
			}
		case "match":
			if len(x.Pairs) < 2 {
				bad("needs at least 2 pairs")
			}
			for _, p := range x.Pairs {
				if len(p) != 2 {
					bad("each pair must have exactly 2 entries")
				}
			}
		case "terminal":
			if x.Check == "" {
				bad("terminal questions need a check script")
			}
		case "text", "upload":
			if strings.TrimSpace(x.Rubric) == "" {
				bad("needs a rubric: scorers grade against it")
			}
		case "signoff":
		default:
			bad("unknown type %q", x.Type)
		}
	}
	return q
}

func (l *loader) lab(dir string, quiz *Quiz) *Lab {
	lf := filepath.Join(dir, "lab.yaml")
	lab := &Lab{Dir: dir}
	if !l.read(lf, lab) {
		return nil
	}
	if lab.ID == "" {
		l.add(lf, "id is required")
	}
	if lab.IdleTimeout > 0 && lab.IdleWarning > 0 && lab.IdleWarning >= lab.IdleTimeout {
		l.add(lf, "idle_warning must be shorter than idle_timeout")
	}
	if lab.IdleWarning == 0 {
		lab.IdleWarning = yamlx.Duration(5 * time.Minute)
	}
	if lab.TaskOrder == "" {
		lab.TaskOrder = "linear"
	}
	if lab.TaskOrder != "linear" && lab.TaskOrder != "free" {
		l.add(lf, "task_order must be linear or free")
	}
	if lab.HintCost < 0 {
		l.add(lf, "hint_cost must not be negative")
	}
	if lab.Compose == "" && lab.Runtime != "cluster" {
		lab.Compose = "compose.yaml"
	}

	if lab.Runtime == "terraform" { // a Terraform lab runs on its cloud's runtime (spec 2026-10-12 §1)
		if lab.Cloud != "aws" {
			l.add(lf, "cloud must be aws for runtime: terraform")
		}
		lab.Runtime = "aws"
	} else if lab.Runtime == "aws" {
		lab.Cloud = "aws"
	} else if lab.Cloud != "" {
		l.add(lf, "cloud is only for runtime: terraform")
	}

	services := map[string]bool{}
	switch lab.Runtime {
	case "local":
		if p, ok := l.file(dir, lab.Compose, lf); ok {
			var c struct {
				Services map[string]yaml.Node `yaml:"services"`
			}
			if err := yamlx.ReadLoose(p, &c); err != nil {
				l.add(p, "%v", err)
			}
			for name := range c.Services {
				services[name] = true
			}
			l.localCompose(p)
		}
	case "cluster":
		services[ToolboxService] = true
		l.clusterLab(dir, lf, lab)
	case "aws":
		services["workspace"] = true // AWS labs get one workspace container (spec §8.2)
		l.awsModule(dir, lf, lab)
	default:
		l.add(lf, "runtime must be local, cluster, terraform (or aws)")
	}
	if lab.AWS != nil && lab.Runtime != "aws" {
		l.add(lf, "aws: is only for runtime: aws")
	}

	if len(lab.Terminals) == 0 {
		l.add(lf, "at least one terminal is required")
	}
	names := map[string]bool{}
	for i := range lab.Terminals {
		term := &lab.Terminals[i]
		if names[term.Name] {
			l.add(lf, "duplicate terminal name %q", term.Name)
		}
		names[term.Name] = true
		if _, _, ok := term.Fixed(); term.Size != "" && !ok {
			l.add(lf, "terminal %q: size must look like 80x24 (40-250 columns, 10-100 rows)", term.Name)
		}
		if lab.Runtime == "cluster" {
			if term.Service != "" {
				l.add(lf, "terminal %q: cluster lab terminals open in the toolbox; drop service", term.Name)
			}
			term.Service = ToolboxService
		}
		if !services[term.Service] {
			l.add(lf, "terminal %q: service %q is not defined in the lab", term.Name, term.Service)
		}
	}
	if lab.Runtime == "cluster" {
		toolbox := func(what string, s *Script) {
			if s == nil {
				return
			}
			if s.RunIn != "" && s.RunIn != ToolboxService {
				l.add(lf, "%s: cluster lab scripts run in the toolbox; drop run_in", what)
			}
			s.RunIn = ToolboxService
		}
		toolbox("lab setup", lab.Setup)
		for _, t := range lab.Tasks {
			toolbox("task "+t.ID+" check", t.Check)
			toolbox("task "+t.ID+" setup", t.Setup)
		}
	}
	if lab.Setup != nil {
		l.script(dir, lf, "lab setup", lab.Setup, services, 60*time.Second)
	}
	if len(lab.Tasks) == 0 {
		l.add(lf, "at least one task is required")
	}
	taskIDs := map[string]bool{}
	for _, t := range lab.Tasks {
		where := "task " + t.ID
		if t.ID == "" {
			l.add(lf, "every task needs an id")
		}
		if taskIDs[t.ID] {
			l.add(lf, "duplicate task id %q", t.ID)
		}
		taskIDs[t.ID] = true
		if t.Instructions == "" {
			l.add(lf, "%s: instructions are required", where)
		} else {
			l.file(dir, t.Instructions, lf)
		}
		if t.Check != nil && t.Quiz != "" {
			l.add(lf, "%s: use either check or quiz, not both", where)
		}
		if t.Check == nil && t.Quiz == "" && !t.HumanReview {
			l.add(lf, "%s: needs a check, a quiz or human_review", where)
		}
		if t.HumanReview && (t.Check != nil || t.Quiz != "") {
			l.add(lf, "%s: human_review tasks are scored by a person: drop check and quiz", where)
		}
		if t.HumanReview && strings.TrimSpace(t.Rubric) == "" {
			l.add(lf, "%s: human_review tasks need a rubric for the scorer", where)
		}
		if !t.HumanReview && t.Rubric != "" {
			l.add(lf, "%s: rubric is only read for human_review tasks", where)
		}
		if t.Check != nil {
			l.readyCheck(lf, where, lab, t.Check)
			l.script(dir, lf, where+" check", t.Check, services, 30*time.Second)
		}
		if t.Setup != nil {
			l.script(dir, lf, where+" setup", t.Setup, services, 60*time.Second)
		}
		if t.Quiz != "" {
			var q *Question
			if quiz != nil {
				q = quiz.Question(t.Quiz)
			}
			if q == nil || q.Type != "terminal" {
				l.add(lf, "%s: quiz %q must be a terminal question in the module's quiz.yaml", where, t.Quiz)
			} else {
				runIn := q.RunIn
				if runIn == "" && len(lab.Terminals) > 0 {
					runIn = lab.Terminals[0].Service
				}
				q.Script = &Script{Script: q.Check, RunIn: runIn}
				l.script(dir, lf, where+" quiz check", q.Script, services, 30*time.Second)
				if t.Points == 0 {
					t.Points = q.Points
				}
			}
		}
		if t.Points == 0 {
			t.Points = 1
		}
		if t.Points < 0 {
			l.add(lf, "%s: points must be positive", where)
		}
		for i, h := range t.Hints {
			if (h.Text == "") == (h.File == "") {
				l.add(lf, "%s: hint %d needs exactly one of text or file", where, i+1)
			}
			if h.File != "" {
				l.file(dir, h.File, lf)
			}
			if c := h.EffectiveCost(lab); c < 0 || c > t.Points {
				l.add(lf, "%s: hint %d cost %.2f must be between 0 and the task's %.2f points", where, i+1, c, t.Points)
			}
		}
	}
	return lab
}

func (l *loader) script(dir, lf, what string, s *Script, services map[string]bool, def time.Duration) {
	if s.Script == "" && len(s.Ready) > 0 { // a ready check: Crucible runs crucible ready (readyCheck checked the names)
		if s.Timeout == 0 {
			s.Timeout = yamlx.Duration(def)
		}
		return
	}
	if s.Script == "" {
		l.add(lf, "%s: script is required", what)
		return
	}
	if p, ok := l.file(dir, s.Script, lf); ok {
		if st, err := os.Stat(p); err == nil && st.Mode()&0o111 == 0 {
			l.add(p, "must be executable (chmod +x)")
		}
	}
	switch {
	case s.RunIn == "":
		l.add(lf, "%s: run_in is required", what)
	case !services[s.RunIn]:
		l.add(lf, "%s: run_in %q is not a service in the lab", what, s.RunIn)
	}
	if s.Timeout == 0 {
		s.Timeout = yamlx.Duration(def)
	}
}

// localServiceKeys are the compose service settings a local lab may use. It is an allowlist: anything else
// (privileged, *_mode/pid/ipc/uts/cgroup, devices, cap_add, security_opt, ports, build, extra_hosts, secrets,
// configs, volumes_from, logging, …) could reach the trainee's laptop.
var localServiceKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true, "env_file": true, "working_dir": true,
	"user": true, "hostname": true, "expose": true, "volumes": true, "tmpfs": true, "healthcheck": true,
	"depends_on": true, "restart": true, "networks": true, "labels": true, "stop_signal": true,
	"stop_grace_period": true, "tty": true, "stdin_open": true, "init": true, "read_only": true, "cap_drop": true,
	"mem_limit": true, "cpus": true, "dns": true, "platform": true, "pull_policy": true,
}

// localPath reports whether p is a path inside the lab directory (no absolute, ~, $VAR or ../ escapes).
func localPath(p string) bool {
	return p != "" && !strings.ContainsAny(p, "~$") && filepath.IsLocal(filepath.Clean(p))
}

// localCompose rejects compose settings that would give a local lab access to the trainee's laptop.
func (l *loader) localCompose(file string) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return // l.file in lab() already reported it
	}
	// docker compose merges every "---" document, so exactly one is allowed.
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if err != io.EOF { // an empty file is reported by lab() as having no services
			l.add(file, "%v", err)
		}
		return
	}
	for {
		var extra yaml.Node
		err := dec.Decode(&extra)
		if err == io.EOF {
			break
		}
		if err != nil || !emptyDoc(&extra) {
			l.add(file, "compose file: multiple YAML documents are not allowed for runtime: local")
			return
		}
	}
	if interpolates(&doc) {
		l.add(file, "compose variable interpolation is not allowed in local labs (use $$ for a literal $)")
		return
	}
	var top map[string]yaml.Node
	if err := doc.Decode(&top); err != nil {
		l.add(file, "%v", err)
		return
	}
	bad := func(where, what string) {
		l.add(file, "%s: %s is not allowed for runtime: local (it can reach the trainee's laptop); use runtime: cluster", where, what)
	}
	declared := map[string]bool{}
	if vols, ok := top["volumes"]; ok {
		var defs map[string]yaml.Node
		_ = vols.Decode(&defs)
		for name := range defs {
			declared[name] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(top)) {
		v := top[k]
		switch {
		case strings.HasPrefix(k, "x-"), k == "version", k == "name":
		case k == "services":
			var svcs map[string]yaml.Node
			if err := v.Decode(&svcs); err != nil {
				l.add(file, "services: %v", err)
				continue
			}
			for _, name := range slices.Sorted(maps.Keys(svcs)) {
				n := svcs[name]
				l.localService(file, name, &n, declared, bad)
			}
		case k == "volumes", k == "networks":
			var defs map[string]map[string]yaml.Node
			if err := v.Decode(&defs); err != nil {
				l.add(file, "%s: %v", k, err)
				continue
			}
			kind := strings.TrimSuffix(k, "s")
			for _, name := range slices.Sorted(maps.Keys(defs)) {
				for _, opt := range slices.Sorted(maps.Keys(defs[name])) {
					o := defs[name][opt]
					switch {
					case opt == "labels", kind == "network" && opt == "internal":
					case kind == "network" && opt == "driver" && o.Value == "bridge":
					default:
						bad(fmt.Sprintf("%s %q", kind, name), opt)
					}
				}
			}
		default:
			bad("compose file", k)
		}
	}
}

func (l *loader) localService(file, name string, n *yaml.Node, declared map[string]bool, bad func(where, what string)) {
	var svc map[string]yaml.Node
	if err := n.Decode(&svc); err != nil {
		l.add(file, "service %q: %v", name, err)
		return
	}
	where := fmt.Sprintf("service %q", name)
	for _, k := range slices.Sorted(maps.Keys(svc)) {
		v := svc[k]
		switch {
		case strings.HasPrefix(k, "x-"): // extensions; yaml.v3 resolves "<<" merges when decoding, so merged keys are checked too
		case k == "volumes":
			localVolumes(where, &v, declared, bad)
		case k == "env_file":
			for _, p := range envFiles(&v) {
				if !localPath(p) {
					bad(where, fmt.Sprintf("env_file %q (a host path outside the lab)", p))
				}
			}
		case !localServiceKeys[k]:
			bad(where, k)
		}
	}
}

var volumeModes = map[string]bool{"ro": true, "rw": true, "z": true, "Z": true, "nocopy": true, "delegated": true,
	"cached": true, "consistent": true, "shared": true, "slave": true, "private": true, "rshared": true, "rslave": true, "rprivate": true}

// localVolumes allows named volumes (declared at the top level), tmpfs, and read-only binds inside the lab
// directory. A writable bind would let the container plant symlinks or rewrite files the agent re-reads.
func localVolumes(where string, n *yaml.Node, declared map[string]bool, bad func(where, what string)) {
	if n.Kind != yaml.SequenceNode {
		bad(where, "volumes that are not a list")
		return
	}
	for _, v := range n.Content {
		var src string
		ro := false
		if v.Kind == yaml.ScalarNode {
			parts := strings.Split(v.Value, ":")
			if len(parts) == 1 {
				continue // anonymous volume
			}
			if last := parts[len(parts)-1]; len(parts) > 2 && func() bool {
				for _, m := range strings.Split(last, ",") {
					if !volumeModes[m] {
						return false
					}
				}
				return true
			}() {
				ro = slices.Contains(strings.Split(last, ","), "ro")
				parts = parts[:len(parts)-1]
			}
			if len(parts) != 2 { // also catches Windows-style "C:\\x:/y"
				bad(where, fmt.Sprintf("volume %q (unsupported syntax)", v.Value))
				continue
			}
			src = parts[0]
		} else {
			var long struct {
				Type     string `yaml:"type"`
				Source   string `yaml:"source"`
				ReadOnly bool   `yaml:"read_only"`
			}
			_ = v.Decode(&long)
			switch long.Type {
			case "tmpfs":
				continue
			case "volume":
				if long.Source != "" && !declared[long.Source] {
					bad(where, fmt.Sprintf("volume %q (not declared in top-level volumes)", long.Source))
				}
				continue
			case "bind":
				src, ro = long.Source, long.ReadOnly
			default:
				bad(where, fmt.Sprintf("volume type %q", long.Type))
				continue
			}
		}
		if declared[src] {
			continue
		}
		if !localPath(src) {
			bad(where, fmt.Sprintf("volume %q (a host path outside the lab)", src))
		} else if !ro {
			bad(where, fmt.Sprintf("writable bind %q (binds must be read-only; use a named volume for state)", src))
		}
	}
}

// envFiles lists env_file paths in any of compose's shapes: "a", ["a", …], [{path: a}, …].
func envFiles(n *yaml.Node) []string {
	switch n.Kind {
	case yaml.ScalarNode:
		return []string{n.Value}
	case yaml.SequenceNode:
		var out []string
		for _, it := range n.Content {
			if it.Kind == yaml.ScalarNode {
				out = append(out, it.Value)
				continue
			}
			var long struct {
				Path string `yaml:"path"`
			}
			_ = it.Decode(&long)
			out = append(out, long.Path)
		}
		return out
	}
	return []string{""} // malformed: rejected as a non-local path
}

// emptyDoc reports whether n is a YAML document with no content (e.g. after a trailing "---").
func emptyDoc(n *yaml.Node) bool {
	return n.Kind == 0 || n.Kind == yaml.DocumentNode && (len(n.Content) == 0 || n.Content[0].Tag == "!!null" && n.Content[0].Value == "")
}

// interpolates reports whether any key or value contains a compose ${VAR}/$VAR reference (anything but $$).
// Compose would resolve it against the agent's environment, leaking paths and secrets.
func interpolates(n *yaml.Node) bool {
	if n.Kind == yaml.ScalarNode && strings.Contains(strings.ReplaceAll(n.Value, "$$", ""), "$") {
		return true
	}
	for _, c := range n.Content {
		if interpolates(c) {
			return true
		}
	}
	return false
}

var (
	tfTypeRe    = regexp.MustCompile(`^[a-z0-9]+_[a-z0-9_]+$`)
	tfAddrRe    = regexp.MustCompile(`^(module\.[a-zA-Z0-9_-]+(\[[^\]]+\])?\.)*[a-z0-9]+_[a-z0-9_]+\.[a-zA-Z0-9_-]+(\[[^\]]+\])?$`)
	awsRegionRe = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`)
	// required_providers may only name HashiCorp's own providers: anything else is a downloaded binary on the runner
	hashicorpProvider = regexp.MustCompile(`^(registry\.terraform\.io/)?hashicorp/[a-z0-9-]+$`)
	// HashiCorp providers that read arbitrary host paths (local_file, local_sensitive_file) or run commands (external)
	tfBannedProviders = map[string]bool{"hashicorp/local": true, "hashicorp/external": true}
)

const (
	maxModuleBytes = 512 << 10 // the module travels in a ConfigMap (1 MiB, base64)
	maxTFFileBytes = 128 << 10
	maxTFDepth     = 64    // HCL's parsers recurse per nesting level; deep input overflows the stack (a fatal error)
	maxTFOpeners   = 4000  // splats and calls recurse too; a lab module needs a few hundred at most
	maxTFTokens    = 50000 // bounds all parser work per file; real lab files are a few thousand tokens
	maxTFUnaryRun  = 64    // !!!… and ---… recurse once per operator with no bracket to count
	maxTFFiles     = 200
)

// The parts of a terraform file awsModule looks at; PartialContent ignores the rest.
var (
	tfTopSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "provider", LabelNames: []string{"name"}}, {Type: "terraform"}, {Type: "module", LabelNames: []string{"name"}},
		{Type: "import"}, {Type: "resource", LabelNames: []string{"type", "name"}},
		{Type: "data", LabelNames: []string{"type", "name"}}, {Type: "ephemeral", LabelNames: []string{"type", "name"}},
		{Type: "action", LabelNames: []string{"type", "name"}}}}
	tfTerraformSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "backend", LabelNames: []string{"type"}}, {Type: "cloud"}, {Type: "required_providers"}}}
	tfModuleSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "source"}}}
)

// awsModule checks an aws lab (spec §4.5, §8.2). Region and price ceiling are required. terraform/ holds a module
// Crucible runs as-is after adding its own provider, backend and variables, so the module must not declare provider,
// backend, cloud or import blocks nor ship tfvars or state; providers must be HashiCorp's; module sources must be local
// so terraform never fetches code from the network. Every .tf and .tf.json is parsed
// with HCL: a regex cannot be made sound for this. This runs inside crucible serve on an author's push, so sizes are
// capped before anything is parsed, nesting depth is capped before the (recursive) parser runs, and no expression is
// ever evaluated: the values lint cares about must be literal strings. hashicorp/local and hashicorp/external (host
// file reads, arbitrary commands) are rejected outright; anything else the module does at plan/apply time (local-exec)
// is the runner sandbox's job, not lint's.
func (l *loader) awsModule(dir, lf string, lab *Lab) {
	if lab.AWS == nil || !awsRegionRe.MatchString(lab.AWS.Region) {
		l.add(lf, "aws.region is required for runtime: aws (e.g. eu-west-1)")
	}
	if lab.AWS == nil || lab.AWS.MaxHourlyUSD <= 0 {
		l.add(lf, "aws.max_hourly_usd must be set above 0 for runtime: aws")
	}
	prices := map[string]float64{}
	if lab.AWS != nil {
		prices = lab.AWS.Prices
		for t, p := range prices {
			if !tfTypeRe.MatchString(t) || !(p > 0) || math.IsInf(p, 0) {
				l.add(lf, "aws.prices: %s needs a resource type and a price above 0 (USD per hour)", t)
			}
		}
		for a, u := range lab.AWS.Usage {
			if !tfAddrRe.MatchString(a) {
				l.add(lf, "aws.usage: %q is not a resource address", a)
			}
			for k, v := range u {
				if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
					l.add(lf, "aws.usage: %s.%s must not be negative", a, k)
				}
			}
		}
	}
	root := filepath.Join(dir, "terraform")
	var tfs []string
	size, files, tooBig := int64(0), 0, false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := strings.ToLower(d.Name())
		if d.IsDir() {
			if name == ".terraform" { // a pre-seeded provider/module cache
				l.add(p, "do not ship .terraform/: Crucible runs terraform init itself")
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
			if info.Size() > maxTFFileBytes {
				tooBig = true
				l.add(p, "%d KiB; keep each file under %d KiB", info.Size()>>10, maxTFFileBytes>>10)
			}
		}
		switch {
		case strings.HasSuffix(name, ".tfvars") || strings.HasSuffix(name, ".tfvars.json"):
			l.add(p, "do not ship %s: Crucible injects the lab's variables", d.Name())
		case strings.HasSuffix(name, ".tfstate") || strings.HasSuffix(name, ".tfstate.backup"):
			l.add(p, "do not ship %s: Crucible stores state per lab", d.Name())
		case strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json"):
			tfs = append(tfs, p)
		}
		if files++; files > maxTFFiles {
			l.add(root, "more than %d files; keep the module smaller", maxTFFiles)
			tooBig = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.add(root, "%v", err)
	}
	if len(tfs) == 0 {
		l.add(lf, "runtime: aws needs a terraform/ directory with at least one .tf file")
	}
	if size > maxModuleBytes {
		l.add(lf, "terraform/ is %d KiB; keep it under %d KiB", size>>10, maxModuleBytes>>10)
		return
	}
	if tooBig {
		return
	}
	l.tfTypes = map[string]string{}
	for _, p := range tfs { // every .tf under terraform/, so local modules (which must live there) are covered
		l.tfFile(root, p, strings.HasSuffix(strings.ToLower(p), ".json"))
	}
	for _, t := range slices.Sorted(maps.Keys(l.tfTypes)) {
		if _, ok := prices[t]; !ok && !pricing.KnownAWS(t) {
			l.add(l.tfTypes[t], "%s: Crucible can't price this resource type yet; declare it under aws.prices (USD per hour)", t)
		}
	}
}

// tfFile applies awsModule's rules to one terraform file (override files included: they are plain .tf to terraform).
func (l *loader) tfFile(root, p string, isJSON bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		l.add(p, "%v", err)
		return
	}
	if prob := tfShape(b, isJSON); prob != "" {
		l.add(p, "%s", prob)
		return
	}
	var f *hcl.File
	var diags hcl.Diagnostics
	if isJSON {
		f, diags = hcljson.Parse(b, filepath.Base(p))
	} else {
		f, diags = hclsyntax.ParseConfig(b, filepath.Base(p), hcl.InitialPos)
	}
	if diags.HasErrors() {
		l.add(p, "%v", diags)
		return
	}
	if isJSON {
		l.tfJSONFileReads(root, p, b)
	} else {
		l.tfFileReads(root, p, f.Body.(*hclsyntax.Body))
	}
	top, _, diags := f.Body.PartialContent(tfTopSchema)
	l.tfDiags(p, diags)
	for _, blk := range top.Blocks {
		switch blk.Type {
		case "provider":
			l.add(p, "do not declare provider blocks (%s): Crucible adds the aws provider with the lab's region and tags", blk.Labels[0])
		case "resource", "data", "ephemeral", "action":
			if blk.Type == "resource" && blk.Labels[0] == "aws_instance" {
				l.tfHibernation(p, blk.Body)
			}
			if blk.Type == "resource" && l.tfTypes[blk.Labels[0]] == "" {
				l.tfTypes[blk.Labels[0]] = p
			}
			if prov, _, _ := strings.Cut(blk.Labels[0], "_"); tfBannedProviders["hashicorp/"+prov] {
				l.add(p, "%s %q: hashicorp/%s is not allowed (it reads host files or runs commands)", blk.Type, blk.Labels[0], prov)
			}
		case "import": // it could adopt another lab's resources into this lab's state
			l.add(p, "do not declare import blocks: a lab creates its own resources")
		case "terraform":
			tb, _, diags := blk.Body.PartialContent(tfTerraformSchema)
			l.tfDiags(p, diags)
			for _, sub := range tb.Blocks {
				switch sub.Type {
				case "backend", "cloud":
					l.add(p, "do not declare a backend or cloud block: Crucible stores state per lab")
				case "required_providers":
					attrs, diags := sub.Body.JustAttributes()
					l.tfDiags(p, diags)
					for name, a := range attrs {
						l.providerSource(p, b, name, a)
					}
				}
			}
		case "module":
			mb, _, diags := blk.Body.PartialContent(tfModuleSchema)
			l.tfDiags(p, diags)
			src, ok := "", true
			if a := mb.Attributes["source"]; a != nil {
				src, ok = tfLiteral(a.Expr, b)
			}
			switch {
			case !ok:
				l.add(p, "module source must be a literal string")
			case !localModule(src):
				l.add(p, "module source %q must be a local path (./…) inside terraform/", src)
			}
		}
	}
}

// tfFileFuncs are terraform's functions that read files. the estimate's terraform plan evaluates the module, so a
// read outside it (the pod's mounted credentials and config) could leak them or steer the price shown to trainees.
var tfFileFuncs = map[string]bool{"file": true, "filebase64": true, "filemd5": true, "filesha1": true,
	"filesha256": true, "filesha512": true, "filebase64sha256": true, "filebase64sha512": true, "fileexists": true,
	"fileset": true, "templatefile": true}

const tfFileReadRule = "file reads (%s) must name a literal relative path inside the module, e.g. \"${path.module}/user_data.sh\""

// tfSafePath is a relative path with no way out of the module copy: not absolute, no ~ (file() expands it), no ..
func tfSafePath(s string) bool {
	return s != "" && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "~") && !strings.ContainsAny(s, "\\\x00") &&
		!slices.Contains(strings.Split(s, "/"), "..")
}

// tfFileReads finds every call to a file-reading function, anywhere in the file (all blocks, nested expressions,
// templates), and allows only literal paths: "a/b", "./a/b", "${path.module}/a/b", or path.module itself as fileset's
// directory; fileset's pattern must be a literal relative path too.
func (l *loader) tfFileReads(root, p string, node hclsyntax.Node) {
	_ = hclsyntax.VisitAll(node, func(n hclsyntax.Node) hcl.Diagnostics {
		call, name := tfFileCall(n)
		if call == nil {
			return nil
		}
		if len(call.Args) == 0 || call.ExpandFinal {
			l.add(p, tfFileReadRule, name)
			return nil
		}
		rel, viaModule, ok := tfPathArg(call.Args[0], name == "fileset")
		if ok && name == "fileset" {
			pat, isLit := tfLiteral(call.Args[1%len(call.Args)], nil)
			ok = len(call.Args) == 2 && isLit && tfSafePath(pat)
		}
		if !ok {
			l.add(p, tfFileReadRule, name)
		} else if name == "templatefile" {
			l.tfTemplate(root, p, rel, viaModule)
		}
		return nil
	})
}

// tfFileCall returns n and its function name (core::file is file) when n calls a file-reading function.
func tfFileCall(n hclsyntax.Node) (*hclsyntax.FunctionCallExpr, string) {
	call, ok := n.(*hclsyntax.FunctionCallExpr)
	if !ok {
		return nil, ""
	}
	name := call.Name
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	if !tfFileFuncs[name] {
		return nil, ""
	}
	return call, name
}

// tfPathArg reads a path argument: a literal relative path, or "${path.module}/<literal relative path>" (viaModule).
// dirOK also accepts path.module on its own.
func tfPathArg(e hclsyntax.Expression, dirOK bool) (rel string, viaModule, ok bool) {
	switch x := e.(type) {
	case *hclsyntax.ScopeTraversalExpr:
		return ".", true, dirOK && tfIsPathModule(x)
	case *hclsyntax.TemplateExpr:
		if s, lit := tfLiteral(x, nil); lit {
			return s, false, tfSafePath(s)
		}
		if len(x.Parts) != 2 {
			return "", false, false
		}
		mod, ok1 := x.Parts[0].(*hclsyntax.ScopeTraversalExpr)
		lit, ok2 := x.Parts[1].(*hclsyntax.LiteralValueExpr)
		if !ok1 || !ok2 || !tfIsPathModule(mod) || lit.Val.Type() != cty.String || lit.Val.IsNull() {
			return "", false, false
		}
		s, found := strings.CutPrefix(lit.Val.AsString(), "/")
		return s, true, found && tfSafePath(s)
	}
	return "", false, false
}

func tfIsPathModule(x *hclsyntax.ScopeTraversalExpr) bool {
	if len(x.Traversal) != 2 || x.Traversal.RootName() != "path" {
		return false
	}
	a, ok := x.Traversal[1].(hcl.TraverseAttr)
	return ok && a.Name == "module"
}

// tfJSONFileReads is tfFileReads for .tf.json, where expressions hide in strings (keys included, escapes decoded):
// every string is parsed as the template terraform would evaluate, after the same shape guard as a .tf file, and its
// calls are checked like native ones. Any string that is not a valid template is a problem (errs toward rejecting).
func (l *loader) tfJSONFileReads(root, p string, b []byte) {
	var v any
	if err := json.Unmarshal(b, &v); err != nil { // tfShape already required valid JSON
		l.add(p, "%v", err)
		return
	}
	check := func(s string) {
		if !strings.Contains(s, "${") && !strings.Contains(s, "%{") {
			return // no template sequence: a literal
		}
		if e := l.tfParseTemplate(p, []byte(s)); e != nil {
			l.tfFileReads(root, p, e)
		}
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			check(x)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for k, e := range x {
				check(k)
				walk(e)
			}
		}
	}
	walk(v)
}

// tfParseTemplate parses b as an HCL template behind tfShape's guard (lexed first, depth/opener/token caps), reporting
// any problem against p; nil means it was reported.
func (l *loader) tfParseTemplate(p string, b []byte) hclsyntax.Expression {
	toks, diags := hclsyntax.LexTemplate(b, "", hcl.InitialPos)
	if diags.HasErrors() {
		l.add(p, "%v", diags)
		return nil
	}
	if prob := tfTokenShape(toks); prob != "" {
		l.add(p, "%s", prob)
		return nil
	}
	e, diags := hclsyntax.ParseTemplate(b, filepath.Base(p), hcl.InitialPos)
	if diags.HasErrors() {
		l.add(p, "%v", diags)
		return nil
	}
	return e
}

// tfTemplate checks a templatefile target: it is evaluated too, so it must be a small regular file in the module,
// parse as a template (behind the same guard as a .tf file) and call no file-reading function itself.
// A literal path is relative to terraform's working directory (root); ${path.module} to the calling file's directory.
func (l *loader) tfTemplate(root, p, rel string, viaModule bool) {
	base := root
	if viaModule {
		base = filepath.Dir(p)
	}
	t := filepath.Join(base, filepath.FromSlash(rel))
	info, err := os.Lstat(t)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTFFileBytes {
		l.add(p, "templatefile %q must be a regular file in terraform/ under %d KiB", rel, maxTFFileBytes>>10)
		return
	}
	b, err := os.ReadFile(t)
	if err != nil || int64(len(b)) > maxTFFileBytes {
		l.add(p, "templatefile %q must be a regular file in terraform/ under %d KiB", rel, maxTFFileBytes>>10)
		return
	}
	e := l.tfParseTemplate(t, b)
	if e == nil {
		return
	}
	reads := false
	_ = hclsyntax.VisitAll(e, func(n hclsyntax.Node) hcl.Diagnostics {
		if call, _ := tfFileCall(n); call != nil {
			reads = true
		}
		return nil
	})
	if reads {
		l.add(p, "templatefile %q must not read files itself", rel)
	}
}

// providerSource checks one required_providers entry: a version string (implied hashicorp/<name>) or an object of
// literal strings whose source, if any, is hashicorp/<name> or registry.terraform.io/hashicorp/<name>.
func (l *loader) providerSource(p string, src []byte, name string, a *hcl.Attribute) {
	source := "hashicorp/" + strings.ToLower(name) // implied when no source is given
	defer func() {
		if tfBannedProviders[strings.TrimPrefix(strings.ToLower(source), "registry.terraform.io/")] {
			l.add(p, "required_providers entry %q: %s is not allowed (it reads host files or runs commands)", name, source)
		}
	}()
	if _, ok := tfLiteral(a.Expr, src); ok {
		return
	}
	kvs, diags := hcl.ExprMap(a.Expr)
	if diags.HasErrors() {
		l.add(p, "required_providers entry %q must be a literal string or object", name)
		return
	}
	for _, kv := range kvs {
		k, ok := tfLiteral(kv.Key, src)
		if !ok {
			k = tfIdent(kv.Key)
		}
		if k == "" {
			l.add(p, "required_providers entry %q: keys must be literal (a name or a plain string)", name)
			continue
		}
		v, ok := tfLiteral(kv.Value, src)
		if !ok {
			l.add(p, "required_providers entry %q: %q must be a literal string", name, k)
			continue
		}
		if k == "source" {
			source = v
			if !hashicorpProvider.MatchString(strings.ToLower(v)) {
				l.add(p, "provider source for %q must be hashicorp/<name> or registry.terraform.io/hashicorp/<name>", name)
			}
		}
	}
}

// tfIdent is a native object key written as a bare identifier (source = …), else "".
func tfIdent(e hcl.Expression) string {
	k, ok := e.(*hclsyntax.ObjectConsKeyExpr)
	if !ok || k.ForceNonLiteral {
		return ""
	}
	if t, ok := k.Wrapped.(*hclsyntax.ScopeTraversalExpr); ok && len(t.Traversal) == 1 {
		return t.Traversal.RootName()
	}
	return ""
}

// tfLiteral returns e's value when it is a literal string, without evaluating anything: a native "…" with no
// interpolation, or a JSON string (read from its source bytes; with a nil context HCL takes JSON strings literally).
func tfLiteral(e hcl.Expression, src []byte) (string, bool) {
	if k, ok := e.(*hclsyntax.ObjectConsKeyExpr); ok {
		e = k.Wrapped
	}
	switch x := e.(type) {
	case *hclsyntax.TemplateExpr:
		if len(x.Parts) == 1 {
			if lit, ok := x.Parts[0].(*hclsyntax.LiteralValueExpr); ok && lit.Val.Type() == cty.String && !lit.Val.IsNull() {
				return lit.Val.AsString(), true
			}
		}
		return "", false
	case hclsyntax.Expression: // any other native expression
		return "", false
	}
	r := e.Range()
	var s string
	if r.Start.Byte < 0 || r.End.Byte > len(src) || r.Start.Byte > r.End.Byte ||
		json.Unmarshal(src[r.Start.Byte:r.End.Byte], &s) != nil {
		return "", false
	}
	return s, true
}

// tfShape rejects, before the recursive HCL parser runs, any terraform file whose nesting could overflow its stack or
// whose bytes the parser would not see the way this check does. .tf: HCL's own lexer (a state machine); a lex error,
// a closer that does not match the innermost opener (hclsyntax recovers per line, so unmatched closers would let the
// openers that follow nest without bound), an unclosed opener, more than maxTFDepth levels or more than
// maxTFOpeners openers is a problem. .tf.json: it must be valid JSON to encoding/json (HCL's JSON scanner is more
// lenient and would keep going where encoding/json stops), and the same depth/opener caps apply. Strings are tokens
// to both, so brackets inside strings neither add nor hide depth.
func tfShape(b []byte, isJSON bool) string {
	depth, deepest, openers := 0, 0, 0
	open := func() {
		depth++
		openers++
		deepest = max(deepest, depth)
	}
	verdict := func() string { return tfVerdict(deepest, openers) }
	if isJSON {
		dec := json.NewDecoder(bytes.NewReader(b))
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				if !json.Valid(b) { // e.g. a second top-level value, which the decoder takes as a stream
					return "invalid JSON"
				}
				return verdict()
			}
			if err != nil {
				return "invalid JSON: " + err.Error()
			}
			switch tok {
			case json.Delim('['), json.Delim('{'):
				open()
			case json.Delim(']'), json.Delim('}'):
				depth--
			}
			if deepest > maxTFDepth || openers > maxTFOpeners {
				return verdict()
			}
		}
	}
	toks, diags := hclsyntax.LexConfig(b, "", hcl.InitialPos)
	if diags.HasErrors() {
		return diags.Error()
	}
	return tfTokenShape(toks)
}

func tfVerdict(deepest, openers int) string {
	switch {
	case deepest > maxTFDepth:
		return fmt.Sprintf("nested too deeply (%d levels; keep it under %d)", deepest, maxTFDepth)
	case openers > maxTFOpeners:
		return fmt.Sprintf("too many brackets (%d; keep it under %d)", openers, maxTFOpeners)
	}
	return ""
}

// tfTokenShape is tfShape's check of lexed HCL (a .tf file, or a template from .tf.json or templatefile).
func tfTokenShape(toks hclsyntax.Tokens) string {
	depth, deepest, openers := 0, 0, 0
	open := func() {
		depth++
		openers++
		deepest = max(deepest, depth)
	}
	verdict := func() string { return tfVerdict(deepest, openers) }
	closes := map[hclsyntax.TokenType]hclsyntax.TokenType{
		hclsyntax.TokenOBrace: hclsyntax.TokenCBrace, hclsyntax.TokenOBrack: hclsyntax.TokenCBrack,
		hclsyntax.TokenOParen: hclsyntax.TokenCParen, hclsyntax.TokenOQuote: hclsyntax.TokenCQuote,
		hclsyntax.TokenOHeredoc: hclsyntax.TokenCHeredoc, hclsyntax.TokenTemplateInterp: hclsyntax.TokenTemplateSeqEnd,
		hclsyntax.TokenTemplateControl: hclsyntax.TokenTemplateSeqEnd,
	}
	isCloser := map[hclsyntax.TokenType]bool{}
	for _, c := range closes {
		isCloser[c] = true
	}
	var stack []hclsyntax.TokenType // expected closers, innermost last
	run := 0                        // consecutive ! and - tokens
	for _, t := range toks {
		if t.Type == hclsyntax.TokenBang || t.Type == hclsyntax.TokenMinus {
			if run++; run > maxTFUnaryRun {
				return fmt.Sprintf("too many operators in a row at line %d (keep it under %d)", t.Range.Start.Line, maxTFUnaryRun)
			}
		} else {
			run = 0
		}
		if c, ok := closes[t.Type]; ok {
			stack = append(stack, c)
			open()
			if v := verdict(); v != "" {
				return v
			}
		} else if isCloser[t.Type] {
			if len(stack) == 0 || stack[len(stack)-1] != t.Type {
				return fmt.Sprintf("unbalanced brackets at line %d", t.Range.Start.Line)
			}
			stack = stack[:len(stack)-1]
			depth--
		}
	}
	if len(stack) > 0 {
		return "unbalanced brackets: unclosed at end of file"
	}
	if len(toks) > maxTFTokens { // checked last so the specific problems above win; lexing is bounded by the size cap
		return fmt.Sprintf("too many tokens (%d; keep it under %d)", len(toks), maxTFTokens)
	}
	return ""
}

// localModule: ./ prefix, no .. element after cleaning (so it stays inside terraform/), no backslashes.
func localModule(s string) bool {
	return strings.HasPrefix(s, "./") && !strings.Contains(s, `\`) &&
		!slices.Contains(strings.Split(path.Clean(s), "/"), "..")
}

func (l *loader) tfDiags(p string, diags hcl.Diagnostics) {
	if diags.HasErrors() {
		l.add(p, "%v", diags)
	}
}

var (
	mdLinkStart = regexp.MustCompile(`!?\[[^\]]*\]\(`)
	mdCode      = regexp.MustCompile("`[^`\\n]*`")
)

// mdTargets returns the link and image targets in Markdown, leaving out fenced blocks (any indent, ``` closes ```,
// ~~~ closes ~~~, an unclosed fence runs to the end), 4-space indented code blocks and inline code spans.
// ponytail: a line scanner, not a Markdown parser; a list item's 4-space continuation after a blank line counts as code.
func mdTargets(b []byte) []string {
	var out []string
	var fence string // the opening run, e.g. "```" or "~~~~"
	prevBlank, prevCode := true, false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSuffix(line, "\r")
		t := strings.TrimLeft(line, " \t")
		if fence != "" {
			if run := strings.TrimLeft(t, fence[:1]); strings.HasPrefix(t, fence) && strings.TrimSpace(run) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:len(t)-len(strings.TrimLeft(t, t[:1]))]
			prevBlank, prevCode = false, true
			continue
		}
		code := (prevBlank || prevCode) && (strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t"))
		prevBlank, prevCode = strings.TrimSpace(line) == "", code
		if code || prevBlank {
			continue
		}
		line = mdCode.ReplaceAllString(line, "")
		for _, m := range mdLinkStart.FindAllStringIndex(line, -1) {
			out = append(out, mdTarget(line[m[1]:]))
		}
	}
	return out
}

// mdTarget reads one link destination: <angle bracketed>, or bare with balanced parentheses; backslash escapes unwrapped.
func mdTarget(s string) string {
	s = strings.TrimLeft(s, " \t")
	var sb strings.Builder
	angle := strings.HasPrefix(s, "<")
	if angle {
		s = s[1:]
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", s[i+1]) >= 0:
			i++
			sb.WriteByte(s[i])
			continue
		case angle && c == '>':
			return sb.String()
		case !angle && (c == ' ' || c == '\t'), !angle && c == ')' && depth == 0:
			return sb.String()
		case !angle && c == '(':
			depth++
		case !angle && c == ')':
			depth--
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

func (l *loader) links(dir string) {
	_ = filepath.WalkDir(filepath.Join(dir, "modules"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(p), ".md") { // noSymlinks reported links; never read through them
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, target := range mdTargets(b) {
			switch {
			case strings.HasPrefix(target, "#"), strings.HasPrefix(target, "/"), strings.Contains(target, "://"), strings.HasPrefix(target, "mailto:"):
			case strings.HasPrefix(target, "assets/"):
				rel, _, _ := strings.Cut(strings.TrimPrefix(target, "assets/"), "#")
				rel, _, _ = strings.Cut(rel, "?")
				if dec, err := url.PathUnescape(rel); err == nil { // my%20file.png is the file "my file.png"
					rel = dec
				}
				if !filepath.IsLocal(filepath.FromSlash(rel)) {
					l.add(p, "asset link %q leaves assets/", target)
					continue
				}
				fp := filepath.Join(dir, "assets", filepath.FromSlash(rel))
				if fi, err := os.Lstat(fp); err != nil || !fi.Mode().IsRegular() {
					l.add(p, "broken asset link %q", target)
				} else if !AssetTypes[strings.ToLower(filepath.Ext(fp))] {
					l.add(p, "asset %q is not an image or font Crucible serves", target)
				}
			default:
				l.add(p, "relative link %q won't resolve in Crucible; use assets/... or a full URL", target)
			}
		}
		return nil
	})
}

var releaseName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,51}[a-z0-9])?$`)
var exactVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+([-+][0-9A-Za-z.+-]+)?$`)
var kindLine = regexp.MustCompile(`(?m)^kind:\s*["']?([A-Za-z]+)`)
var safePath = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// MaxChartTimeouts bounds a lab's install inside the server's 15m provisioning budget (a lab on the trainee's cluster),
// with room for the rest.
const MaxChartTimeouts = 12 * time.Minute

// labResources checks cluster.resources: valid, positive quantities, cpu, memory and pods at least the floor
// (MinLabResources, MinLabPods), requests within limits, pods at most MaxLabPods.
func (l *loader) labResources(lf string, r *LabResources, nsOnly bool) {
	if r == nil {
		return
	}
	defaults, _ := DefaultsFor(nsOnly)
	minRes, minPods, what := MinLabResources, MinLabPods, "what the lab's virtual cluster and toolbox need"
	if nsOnly {
		minRes, minPods, what = MinNamespaceLabResources, MinNamespaceLabPods, "what the lab's toolbox needs"
	}
	qty := map[string]resource.Quantity{}
	for _, f := range []struct{ name, v string }{{"cpu", r.CPU}, {"memory", r.Memory}, {"cpu_limit", r.CPULimit}, {"memory_limit", r.MemoryLimit}, {"storage", r.Storage}} {
		if f.v == "" {
			continue
		}
		q, err := resource.ParseQuantity(f.v)
		switch {
		case err != nil:
			l.add(lf, "cluster.resources.%s: %q is not a quantity (use 1500m, 4, 6Gi)", f.name, f.v)
		case q.Sign() <= 0:
			l.add(lf, "cluster.resources.%s: %q must be more than zero", f.name, f.v)
		default:
			qty[f.name] = q
		}
	}
	// The vCluster, its CoreDNS and the toolbox need this much of any lab.
	for _, name := range []string{"cpu", "memory"} {
		if q, ok := qty[name]; ok && q.Cmp(resource.MustParse(minRes[name])) < 0 {
			l.add(lf, "cluster.resources.%s: %s is less than %s, %s", name, q.String(), minRes[name], what)
		}
	}
	// A side left out counts at its default, so {memory: 10Gi} is checked against the default 8Gi limit.
	for _, p := range [][2]string{{"cpu", "cpu_limit"}, {"memory", "memory_limit"}} {
		req, lim := resource.MustParse(defaults[p[0]]), resource.MustParse(defaults[p[1]])
		bad := false
		if q, ok := qty[p[0]]; ok {
			req = q
		} else if r.field(p[0]) != "" {
			bad = true // already reported
		}
		if q, ok := qty[p[1]]; ok {
			lim = q
		} else if r.field(p[1]) != "" {
			bad = true
		}
		if !bad && req.Cmp(lim) > 0 {
			l.add(lf, "cluster.resources.%s (%s) is more than %s (%s); a field left out counts at its default", p[0], req.String(), p[1], lim.String())
		}
	}
	switch {
	case r.Pods == nil:
	case *r.Pods < minPods:
		l.add(lf, "cluster.resources.pods: %d is less than %d, %s", *r.Pods, minPods, what)
	case *r.Pods > MaxLabPods:
		l.add(lf, "cluster.resources.pods: %d must be from %d to %d", *r.Pods, minPods, MaxLabPods)
	}
}

var (
	webName    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$`)
	webService = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// MaxVClusterWebService is the longest service name a vCluster lab's web entry may use: vCluster syncs a Service to
// the host as <service>-x-lab-<12-hex id>-x-vc and shortens a name past 63 characters with a hash.
const MaxVClusterWebService = 63 - len("-x-lab-") - 12 - len("-x-vc")

// labWeb checks cluster.web: at most 3 entries, unique DNS-label names of at most 15 characters (they sit in a
// hostname), DNS-1035 service names (at most MaxVClusterWebService in a vCluster lab), ports 1 to 65535.
func (l *loader) labWeb(lf string, web []LabWeb, vcluster bool) {
	if len(web) > 3 {
		l.add(lf, "cluster.web: %d entries; a lab may offer at most 3", len(web))
	}
	seen := map[string]bool{}
	for i, w := range web {
		if !webName.MatchString(w.Name) {
			l.add(lf, "cluster.web[%d].name: %q must be a lowercase DNS label of at most 15 characters", i, w.Name)
		}
		if seen[w.Name] {
			l.add(lf, "cluster.web[%d].name: duplicate name %q", i, w.Name)
		}
		seen[w.Name] = true
		if !webService.MatchString(w.Service) {
			l.add(lf, "cluster.web[%d].service: %q must be a service name (lowercase letters, digits and dashes, starting with a letter)", i, w.Service)
		} else if vcluster && len(w.Service) > MaxVClusterWebService {
			l.add(lf, "cluster.web[%d].service: a vCluster lab's service names are at most %d characters (vCluster renames longer ones)", i, MaxVClusterWebService)
		}
		if w.Port < 1 || w.Port > 65535 {
			l.add(lf, "cluster.web[%d].port: %d must be from 1 to 65535", i, w.Port)
		}
	}
}

// clusterLab checks a runtime: cluster lab's charts (spec 2026-10-11 §1).
func (l *loader) clusterLab(dir, lf string, lab *Lab) {
	if lab.Compose != "" {
		l.add(lf, "cluster labs now install Helm charts; compose files are for laptop labs")
	}
	if lab.Cluster == nil || len(lab.Cluster.Charts) == 0 {
		l.add(lf, "cluster labs now install Helm charts: add cluster.charts (compose files are for laptop labs)")
		return
	}
	switch lab.Cluster.Isolation {
	case "", "vcluster", "namespace":
	default:
		l.add(lf, "cluster.isolation: %q must be vcluster or namespace", lab.Cluster.Isolation)
	}
	if lab.Cluster.NamespaceOnly() && lab.Cluster.ClusterWide {
		l.add(lf, "cluster.isolation: a namespace-only lab can't create cluster-wide resources: drop cluster_wide or use isolation: vcluster")
	}
	l.labResources(lf, lab.Cluster.Resources, lab.Cluster.NamespaceOnly())
	l.labWeb(lf, lab.Cluster.Web, !lab.Cluster.NamespaceOnly())
	seen := map[string]bool{}
	var total time.Duration
	defer func() {
		if total > MaxChartTimeouts {
			l.add(lf, "the charts' timeouts add up to %s; keep them within %s (a lab has 15m to start)", total, MaxChartTimeouts)
		}
	}()
	for i := range lab.Cluster.Charts {
		c := &lab.Cluster.Charts[i]
		if !releaseName.MatchString(c.Name) {
			l.add(lf, "chart %q: the release name must be lowercase letters, digits and dashes, at most 53 characters", c.Name)
		}
		if seen[c.Name] {
			l.add(lf, "duplicate release name %q", c.Name)
		}
		seen[c.Name] = true
		if c.Timeout == 0 {
			c.Timeout = yamlx.Duration(5 * time.Minute)
		}
		if c.Timeout < yamlx.Duration(time.Second) { // the agent takes whole seconds
			l.add(lf, "chart %q: timeout must be at least 1s", c.Name)
		}
		total += time.Duration(c.Timeout)
		for _, p := range []string{c.Path, c.Values} { // the agent puts these in a shell command and refuses anything else
			if p != "" && !safePath.MatchString(p) {
				l.add(lf, "chart %q: %q may use only letters, digits, '.', '_', '-' and '/'", c.Name, p)
			}
		}
		if c.Values != "" {
			l.file(dir, c.Values, lf)
		}
		rel := filepath.FromSlash(c.Path)
		if !filepath.IsLocal(rel) {
			l.add(lf, "chart %q: path %q must stay inside the lab", c.Name, c.Path)
			continue
		}
		chartDir := filepath.Join(dir, rel)
		if _, err := os.Stat(filepath.Join(chartDir, "Chart.yaml")); err != nil {
			l.add(lf, "chart %q: no chart folder at %s (it needs a Chart.yaml)", c.Name, c.Path)
			continue
		}
		l.chartDeps(dir, chartDir)
		if !lab.Cluster.ClusterWide {
			l.chartKinds(chartDir)
		}
	}
}

// chartDeps refuses dependencies that are not pinned to an exact version from https://, oci:// or a file:// path
// inside the lab.
func (l *loader) chartDeps(labDir, chartDir string) {
	p := filepath.Join(chartDir, "Chart.yaml")
	var c struct {
		Dependencies []struct {
			Name, Version, Repository string
		} `yaml:"dependencies"`
	}
	if err := yamlx.ReadLoose(p, &c); err != nil {
		l.add(p, "%v", err)
		return
	}
	for _, d := range c.Dependencies {
		switch {
		case strings.HasPrefix(d.Repository, "file://") && strings.HasPrefix(strings.TrimPrefix(d.Repository, "file://"), "/"):
			l.add(p, "dependency %q: file:// must stay inside the lab", d.Name) // Helm reads file:///x as the absolute path /x
		case strings.HasPrefix(d.Repository, "file://"):
			target, err := filepath.Rel(labDir, filepath.Join(chartDir, filepath.FromSlash(strings.TrimPrefix(d.Repository, "file://"))))
			if err != nil || !filepath.IsLocal(target) {
				l.add(p, "dependency %q: file:// must stay inside the lab", d.Name)
			}
		case strings.HasPrefix(d.Repository, "https://"), strings.HasPrefix(d.Repository, "oci://"):
		default:
			l.add(p, "dependency %q: the repository must be https://, oci:// or file://", d.Name)
		}
		if !exactVersion.MatchString(d.Version) {
			l.add(p, "dependency %q: pin an exact version (like 18.0.1), not %q", d.Name, d.Version)
		}
	}
}

// chartKinds is lint's hint for undeclared cluster-wide resources; the agent enforces it on the rendered chart.
func (l *loader) chartKinds(chartDir string) {
	if entries, _ := os.ReadDir(filepath.Join(chartDir, "crds")); len(entries) > 0 {
		l.add(filepath.Join(chartDir, "crds"), "crds/ installs cluster-wide resources: set cluster_wide: true")
	}
	_ = filepath.WalkDir(filepath.Join(chartDir, "templates"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, m := range kindLine.FindAllStringSubmatch(string(b), -1) {
			if agentproto.ClusterScopedKinds[m[1]] {
				l.add(p, "%s is cluster-wide: set cluster_wide: true", m[1])
				return nil
			}
		}
		return nil
	})
}

// readyCheck validates a ready: check: cluster labs only, either script or ready, names of this lab's releases.
func (l *loader) readyCheck(lf, where string, lab *Lab, s *Script) {
	if len(s.Ready) == 0 {
		return
	}
	if lab.Runtime != "cluster" {
		l.add(lf, "%s: ready: is for cluster labs", where)
		return
	}
	if s.Script != "" {
		l.add(lf, "%s: a check has either script or ready, not both", where)
	}
	if len(s.Ready) == 1 && s.Ready[0] == "all" {
		return
	}
	names := map[string]bool{}
	if lab.Cluster != nil {
		for _, c := range lab.Cluster.Charts {
			names[c.Name] = true
		}
	}
	for _, r := range s.Ready {
		if !names[r] {
			l.add(lf, "%s: ready: %s is not a release of this lab", where, r)
		}
	}
}

var (
	tfInstanceSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "hibernation"}},
		Blocks: []hcl.BlockHeaderSchema{{Type: "root_block_device"}}}
	tfRootDiskSchema = &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "encrypted"}}}
)

// tfHibernation: a hibernating machine writes its RAM to its root disk, and AWS hibernates only to an encrypted one
// (otherwise the launch fails after the trainee waited for it). hibernation set to anything but a literal false needs
// root_block_device { encrypted = true }.
func (l *loader) tfHibernation(p string, body hcl.Body) {
	c, _, _ := body.PartialContent(tfInstanceSchema)
	a := c.Attributes["hibernation"]
	if a == nil || tfBool(a.Expr) == "false" {
		return
	}
	for _, b := range c.Blocks {
		rc, _, _ := b.Body.PartialContent(tfRootDiskSchema)
		if e := rc.Attributes["encrypted"]; e != nil && tfBool(e.Expr) == "true" {
			return
		}
	}
	l.add(p, "aws_instance with hibernation needs root_block_device { encrypted = true } (AWS hibernates only to an encrypted root disk)")
}

// tfBool is a literal bool's value, "" for anything else (a variable, an expression).
func tfBool(e hcl.Expression) string {
	v, d := e.Value(nil)
	if d.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.Bool {
		return ""
	}
	if v.True() {
		return "true"
	}
	return "false"
}
