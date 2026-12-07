package content

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// base is a minimal valid training. Tests override single files to break it.
var base = map[string]string{
	"training.yaml":               "id: t1\ntitle: T1\nmodules: [m1]\n",
	"modules/m1/module.yaml":      "title: M1\nitems:\n  - reading: reading/intro.md\n  - quiz: quiz.yaml\n  - lab: lab\n",
	"modules/m1/reading/intro.md": "# Intro to the Forge\nHello.\n",
	"modules/m1/quiz.yaml": `questions:
  - {id: q1, type: single, prompt: P, options: [a, b], answer: 1}
  - {id: q2, type: terminal, prompt: "Port?", check: checks/q2.sh}
`,
	"modules/m1/lab/lab.yaml": `id: l1
runtime: local
terminals: [{name: shell, service: box}]
tasks:
  - id: t1
    instructions: tasks/t1.md
    check: {script: checks/t1.sh, run_in: box}
    points: 2
    hints:
      - text: nudge
      - file: hints/sol.md
        cost: 1
  - id: t2
    instructions: tasks/t2.md
    setup: {script: setup/t2.sh, run_in: box}
    quiz: q2
`,
	"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n",
	"modules/m1/lab/tasks/t1.md":  "Do t1",
	"modules/m1/lab/tasks/t2.md":  "Do t2",
	"modules/m1/lab/checks/t1.sh": "#!/bin/sh\nexit 0\n",
	"modules/m1/lab/checks/q2.sh": "#!/bin/sh\nexit 0\n",
	"modules/m1/lab/setup/t2.sh":  "#!/bin/sh\nexit 0\n",
	"modules/m1/lab/hints/sol.md": "the answer",
}

func tree(t *testing.T, override map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{}
	for k, v := range base {
		files[k] = v
	}
	for k, v := range override {
		files[k] = v
	}
	for name, body := range files {
		if body == "<delete>" {
			continue
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") && body != "<noexec>" {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadMinimalAppliesDefaults(t *testing.T) {
	tr, probs := Load(tree(t, nil))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	if tr.Progression != "linear" {
		t.Errorf("progression default = %q", tr.Progression)
	}
	m := tr.Module("m1")
	if m.Items[0].Title != "Intro to the Forge" || m.Items[0].ID != "intro" {
		t.Errorf("reading item = %+v", m.Items[0])
	}
	if m.Quiz.PassThreshold != 0.8 || m.Quiz.Question("q1").Points != 1 {
		t.Errorf("quiz defaults: %+v", m.Quiz)
	}
	lab := m.Lab
	if lab.IdleWarning.D() != 5*time.Minute || lab.TaskOrder != "linear" || lab.Compose != "compose.yaml" {
		t.Errorf("lab defaults: %+v", lab)
	}
	t1 := lab.Task("t1")
	if t1.Check.Timeout.D() != 30*time.Second {
		t.Errorf("check timeout default = %v", t1.Check.Timeout.D())
	}
	if t1.Hints[0].EffectiveCost(lab) != 0 || t1.Hints[1].EffectiveCost(lab) != 1 {
		t.Errorf("hint costs wrong")
	}
	t2 := lab.Task("t2")
	if t2.Setup.Timeout.D() != 60*time.Second || t2.Points != 1 {
		t.Errorf("t2 = %+v", t2)
	}
	q2 := m.Quiz.Question("q2")
	if q2.Script == nil || q2.Script.RunIn != "box" {
		t.Errorf("terminal question script not resolved: %+v", q2.Script)
	}
}

func TestLoadProblems(t *testing.T) {
	cases := map[string]struct {
		override map[string]string
		want     string
	}{
		"negative hours":               {map[string]string{"training.yaml": "id: t1\ntitle: T\nmodules: [m1]\nestimated_hours: -1\n"}, "estimated_hours"},
		"unknown completion":           {map[string]string{"modules/m1/module.yaml": "title: M\ncompletion: vibes\nitems:\n  - reading: reading/intro.md\n"}, "completion must be all_items or score"},
		"score needs threshold":        {map[string]string{"modules/m1/module.yaml": "title: M\ncompletion: score\nitems:\n  - reading: reading/intro.md\n"}, "threshold"},
		"threshold without score":      {map[string]string{"modules/m1/module.yaml": "title: M\nthreshold: 0.5\nitems:\n  - reading: reading/intro.md\n"}, "threshold only applies"},
		"negative attempts":            {map[string]string{"modules/m1/quiz.yaml": "max_attempts: -1\nquestions:\n  - {id: q1, type: single, prompt: P, options: [a, b], answer: 1}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "max_attempts"},
		"negative cooldown":            {map[string]string{"modules/m1/quiz.yaml": "cooldown: -5m\nquestions:\n  - {id: q1, type: single, prompt: P, options: [a, b], answer: 1}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "cooldown must not be negative"},
		"broken asset link":            {map[string]string{"modules/m1/reading/intro.md": "# R\n\n![x](assets/missing.png)\n"}, "broken asset link"},
		"asset traversal":              {map[string]string{"modules/m1/reading/intro.md": "# R\n\n![x](assets/../training.yaml)\n"}, "leaves assets/"},
		"asset not servable":           {map[string]string{"modules/m1/reading/intro.md": "# R\n\n[x](assets/a.sh)\n", "assets/a.sh": "x"}, "not an image or font"},
		"relative link":                {map[string]string{"modules/m1/reading/intro.md": "# R\n\nSee [the lab](../m2/lab/tasks/01.md).\n"}, "won't resolve"},
		"lab task link":                {map[string]string{"modules/m1/lab/tasks/t1.md": "see [x](other.md)"}, "won't resolve"},
		"text needs rubric":            {map[string]string{"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: text, prompt: \"Why?\"}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "needs a rubric"},
		"upload needs rubric":          {map[string]string{"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: upload, prompt: Attach}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "needs a rubric"},
		"review needs rubric":          {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "    check: {script: checks/t1.sh, run_in: box}\n", "    human_review: true\n", 1)}, "human_review tasks need a rubric"},
		"review with check":            {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "    points: 2\n", "    points: 2\n    human_review: true\n    rubric: R\n", 1)}, "scored by a person: drop check and quiz"},
		"terminal size malformed":      {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "service: box}]", "service: box, size: 80by24}]", 1)}, `terminal "shell": size must look like 80x24`},
		"terminal size too small":      {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "service: box}]", "service: box, size: 10x2}]", 1)}, `terminal "shell": size must look like 80x24`},
		"rubric on a checked task":     {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "    points: 2\n", "    points: 2\n    rubric: R\n", 1)}, "rubric is only read for human_review tasks"},
		"missing title":                {map[string]string{"training.yaml": "id: t1\nmodules: [m1]\n"}, "title is required"},
		"bad runtime":                  {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "local", "moon", 1)}, "runtime must be"},
		"unknown service":              {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "service: box", "service: nope", 1)}, `service "nope"`},
		"not executable":               {map[string]string{"modules/m1/lab/checks/t1.sh": "<noexec>"}, "must be executable"},
		"idle warning":                 {map[string]string{"modules/m1/lab/lab.yaml": "idle_timeout: 5m\nidle_warning: 5m\n" + base["modules/m1/lab/lab.yaml"]}, "idle_warning must be shorter"},
		"answer range":                 {map[string]string{"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: single, prompt: P, options: [a, b], answer: 7}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "answer must be an option index"},
		"missing answer":               {map[string]string{"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: single, prompt: P, options: [a, b]}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "answer is required"},
		"quiz not terminal":            {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "quiz: q2", "quiz: q1", 1)}, "terminal question"},
		"hint too costly":              {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "cost: 1", "cost: 5", 1)}, "hint 2 cost"},
		"path escape":                  {map[string]string{"modules/m1/module.yaml": "title: M1\nitems:\n  - reading: ../../../etc/passwd\n"}, "must stay inside"},
		"reading id quiz":              {map[string]string{"modules/m1/module.yaml": "title: M1\nitems:\n  - reading: reading/quiz.md\n", "modules/m1/reading/quiz.md": "# Q\n"}, `reading id "quiz" is reserved`},
		"reading id lab":               {map[string]string{"modules/m1/module.yaml": "title: M1\nitems:\n  - reading: lab.md\n", "modules/m1/lab.md": "# L\n"}, `reading id "lab" is reserved`},
		"lab is module dir":            {map[string]string{"modules/m1/module.yaml": "title: M1\nitems:\n  - lab: .\n", "modules/m1/lab.yaml": base["modules/m1/lab/lab.yaml"]}, "lab must be its own directory"},
		"local privileged":             {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    privileged: true\n"}, "privileged"},
		"local host net":               {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    network_mode: host\n"}, "network_mode is not allowed"},
		"local pid host":               {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    pid: host\n"}, "pid is not allowed"},
		"local ipc host":               {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    ipc: host\n"}, "ipc is not allowed"},
		"local cap_add":                {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    cap_add: [SYS_ADMIN]\n"}, "cap_add"},
		"local devices":                {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    devices: [/dev/kvm]\n"}, "devices"},
		"local abs bind":               {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"/etc:/host-etc\"]\n"}, "host path"},
		"local home bind":              {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"~/.ssh:/k\"]\n"}, "host path"},
		"local long bind":              {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [{type: bind, source: /var/run/docker.sock, target: /s}]\n"}, "host path"},
		"local escape bind":            {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"../../..:/up\"]\n"}, "host path"},
		"local security_opt":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    security_opt: [\"seccomp:unconfined\"]\n"}, "security_opt"},
		"local userns":                 {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    userns_mode: host\n"}, "userns_mode"},
		"local uts":                    {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    uts: host\n"}, "uts"},
		"local cgroup":                 {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    cgroup: host\n"}, "cgroup"},
		"local ports":                  {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    ports: [\"80:80\"]\n"}, "ports"},
		"local build":                  {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    build: /\n"}, "build"},
		"local volumes_from":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes_from: [other]\n"}, "volumes_from"},
		"local extra_hosts":            {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    extra_hosts: [\"h:host-gateway\"]\n"}, "extra_hosts"},
		"local npipe volume":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [{type: npipe, source: x, target: /x}]\n"}, `volume type "npipe"`},
		"local env_file abs":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    env_file: /etc/environment\n"}, "env_file"},
		"local env_file home":          {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    env_file: [\"~/.aws/credentials\"]\n"}, "env_file"},
		"local env_file long":          {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    env_file: [{path: ../../x}]\n"}, "env_file"},
		"top secrets":                  {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\nsecrets:\n  k:\n    file: /etc/shadow\n"}, "secrets is not allowed"},
		"top configs":                  {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\nconfigs:\n  c:\n    file: /etc/hosts\n"}, "configs is not allowed"},
		"top include":                  {map[string]string{"modules/m1/lab/compose.yaml": "include: [/etc/x.yaml]\nservices:\n  box:\n    image: alpine:3.22\n"}, "include is not allowed"},
		"volume driver_opts":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\nvolumes:\n  data:\n    driver_opts: {type: none, o: bind, device: /}\n"}, "driver_opts"},
		"external volume":              {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\nvolumes:\n  data:\n    external: true\n"}, "external"},
		"host network driver":          {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\nnetworks:\n  n:\n    driver: host\n"}, `network "n": driver`},
		"merged privileged":            {map[string]string{"modules/m1/lab/compose.yaml": "x-c: &c {image: alpine:3.22, privileged: true}\nservices:\n  box:\n    <<: *c\n"}, "privileged"},
		"service not a map":            {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box: [image]\n"}, "box"},
		"volumes not a list":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: /:/h\n"}, "volumes that are not a list"},
		"bind via $VAR":                {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"${HOME}:/h\"]\n"}, "interpolation is not allowed"},
		"multi-document":               {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n---\nservices:\n  box:\n    privileged: true\n    volumes: [\"/:/host:ro\"]\n"}, "multiple YAML documents"},
		"multi-document empty first":   {map[string]string{"modules/m1/lab/compose.yaml": "---\n---\nservices:\n  box:\n    privileged: true\n"}, "multiple YAML documents"},
		"rw short bind":                {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"./files:/files\"]\n"}, "writable bind"},
		"rw short bind explicit":       {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"./files:/files:rw\"]\n"}, "writable bind"},
		"rw long bind":                 {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [{type: bind, source: ./files, target: /f}]\n"}, "writable bind"},
		"rw long bind false":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [{type: bind, source: ./files, target: /f, read_only: false}]\n"}, "writable bind"},
		"windows drive bind":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"C:\\\\:/host:ro\"]\n"}, "unsupported syntax"},
		"undeclared named volume long": {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [{type: volume, source: nope, target: /d}]\n"}, "not declared"},
		"quoted merge key":             {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    \"<<\": {privileged: true}\n"}, "<<"},
		"bind ro up":                   {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    volumes: [\"../x:/x:ro\"]\n"}, "host path"},
		"interp PATH env":              {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    environment: [\"X=${PATH}\"]\n"}, "interpolation is not allowed"},
		"interp HOME label":            {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    labels: {a: $HOME}\n"}, "interpolation is not allowed"},
		"interp default image":         {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: evil.example${DOCKER_CONFIG:-y}:x\n"}, "interpolation is not allowed"},
		"interp default env map":       {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    environment: {X: \"${X:-y}\"}\n"}, "interpolation is not allowed"},
		"interp in key":                {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    labels: {\"$K\": v}\n"}, "interpolation is not allowed"},
		"interp odd dollars":           {map[string]string{"modules/m1/lab/compose.yaml": "services:\n  box:\n    image: alpine:3.22\n    command: \"echo $$$HOME\"\n"}, "interpolation is not allowed"},
		"bad regex":                    {map[string]string{"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: regex, prompt: P, answer: '('}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n"}, "regex"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tr, probs := Load(tree(t, c.override))
			if tr != nil {
				t.Fatal("expected nil training when problems exist")
			}
			var all []string
			for _, p := range probs {
				all = append(all, p.String())
			}
			if !strings.Contains(strings.Join(all, "\n"), c.want) {
				t.Fatalf("want problem containing %q, got:\n%s", c.want, strings.Join(all, "\n"))
			}
		})
	}
}

func TestLoadRejectsSymlinks(t *testing.T) {
	dir := tree(t, nil)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "modules/m1/reading/intro.md")+".lnk"); err != nil {
		t.Fatal(err)
	}
	tr, probs := Load(dir)
	if tr != nil || len(probs) == 0 || !strings.Contains(probs[0].String(), "symlinks are not allowed") {
		t.Fatalf("symlink must be rejected, got %v", probs)
	}
}

func TestLocalComposeAllowsNamedVolumesAndRelativeBinds(t *testing.T) {
	compose := `x-common: &common {image: "alpine:3.22"}
services:
  box:
    <<: *common
    cap_drop: [ALL]
    env_file: [lab.env, {path: more.env, required: false}]
    networks: [inner]
    volumes: ["data:/data", "./files:/files:ro", /scratch, {type: volume, source: data, target: /d2}, {type: tmpfs, target: /t}, {type: bind, source: ./ro, target: /r, read_only: true}, "./ro2:/r2:ro,z"]
volumes: {data: {}, logs: {labels: {a: b}}}
networks: {inner: {internal: true}, plain: {driver: bridge}}
`
	_, probs := Load(tree(t, map[string]string{"modules/m1/lab/compose.yaml": compose}))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
}

func TestLocalComposeAllowsEscapedDollarAndTrailingEmptyDocument(t *testing.T) {
	compose := "services:\n  box:\n    image: alpine:3.22\n    command: echo $$HOME\n---\n"
	_, probs := Load(tree(t, map[string]string{"modules/m1/lab/compose.yaml": compose}))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
}

// clusterTree is base with its lab turned into a cluster lab: one chart, scripts in the toolbox.
func clusterTree(t *testing.T, override map[string]string) string {
	t.Helper()
	files := map[string]string{
		"modules/m1/lab/lab.yaml": `id: l1
runtime: cluster
cluster:
  charts:
    - {name: shop, path: charts/shop, values: values/shop.yaml}
terminals: [{name: shell}]
tasks:
  - id: t1
    instructions: tasks/t1.md
    check: {script: checks/t1.sh}
  - id: t2
    instructions: tasks/t2.md
    setup: {script: setup/t2.sh}
    check: {ready: [shop]}
`,
		"modules/m1/lab/compose.yaml":                      "<delete>",
		"modules/m1/lab/hints/sol.md":                      "<delete>",
		"modules/m1/lab/charts/shop/Chart.yaml":            "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"modules/m1/lab/charts/shop/templates/deploy.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: shop}\n",
		"modules/m1/lab/values/shop.yaml":                  "replicas: 1\n",
	}
	maps.Copy(files, override)
	return tree(t, files)
}

func TestClusterLabLoads(t *testing.T) {
	tr, probs := Load(clusterTree(t, nil))
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	lab := tr.Modules[0].Lab
	if c := lab.Cluster.Charts[0]; c.Timeout.D() != 5*time.Minute || c.Values != "values/shop.yaml" {
		t.Fatalf("chart defaults: %+v", c)
	}
	if lab.Terminals[0].Service != ToolboxService || lab.Tasks[0].Check.RunIn != ToolboxService || lab.Tasks[1].Setup.RunIn != ToolboxService {
		t.Fatalf("everything runs in the toolbox: %+v %+v", lab.Terminals, lab.Tasks[0].Check)
	}
	if !slices.Equal(lab.Tasks[1].Check.Ready, []string{"shop"}) {
		t.Fatalf("ready check: %+v", lab.Tasks[1].Check)
	}
}

func TestClusterLabRules(t *testing.T) {
	labWith := func(cluster, extra string) string {
		return "id: l1\nruntime: cluster\n" + cluster + "terminals: [{name: shell}]\ntasks:\n  - id: t1\n    instructions: tasks/t1.md\n    check: {script: checks/t1.sh}\n" + extra
	}
	one := "cluster:\n  charts:\n    - {name: shop, path: charts/shop}\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"no cluster block": {map[string]string{"modules/m1/lab/lab.yaml": labWith("", "")}, "cluster labs now install Helm charts"},
		"compose given":    {map[string]string{"modules/m1/lab/lab.yaml": labWith(one, "compose: compose.yaml\n")}, "compose files are for laptop labs"},
		"no chart folder":  {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: charts/nope}\n", "")}, "no chart folder"},
		"escaping path":    {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: ../../x}\n", "")}, "must stay inside"},
		"bad release name": {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: Shop_1, path: charts/shop}\n", "")}, "release name"},
		"duplicate name":   {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: charts/shop}\n    - {name: shop, path: charts/shop}\n", "")}, "duplicate release"},
		"terminal service": {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(labWith(one, ""), "{name: shell}", "{name: shell, service: web}", 1)}, "terminals open in the toolbox"},
		"run_in":           {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(labWith(one, ""), "{script: checks/t1.sh}", "{script: checks/t1.sh, run_in: web}", 1)}, "scripts run in the toolbox"},
		"aws block":        {map[string]string{"modules/m1/lab/lab.yaml": labWith(one, "aws: {region: eu-west-1, max_hourly_usd: 1}\n")}, "aws: is only for runtime: aws"},
		"ready unknown":    {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(labWith(one, ""), "{script: checks/t1.sh}", "{ready: [nope]}", 1)}, "ready: nope is not a release"},
		"ready and script": {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(labWith(one, ""), "{script: checks/t1.sh}", "{script: checks/t1.sh, ready: [shop]}", 1)}, "either script or ready"},
		"floating dep": {map[string]string{"modules/m1/lab/charts/shop/Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n  - {name: redis, version: \"^18.0.0\", repository: https://charts.bitnami.com/bitnami}\n"},
			"exact version"},
		"http dep": {map[string]string{"modules/m1/lab/charts/shop/Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n  - {name: redis, version: 18.0.1, repository: http://charts.example.com}\n"},
			"https://, oci:// or file://"},
		"undeclared cluster-wide": {map[string]string{"modules/m1/lab/charts/shop/templates/role.yaml": "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: r}\n"},
			"ClusterRole is cluster-wide: set cluster_wide: true"},
		"absolute file dep": {map[string]string{"modules/m1/lab/charts/shop/Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n  - {name: lib, version: 0.1.0, repository: \"file:///etc\"}\n"},
			"file:// must stay inside the lab"},
		"crds folder": {map[string]string{"modules/m1/lab/charts/shop/crds/x.yaml": "kind: CustomResourceDefinition\n"}, "crds/ installs cluster-wide"},
		"path with a space": {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: charts/my shop}\n", ""),
			"modules/m1/lab/charts/my shop/Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\n"}, "letters, digits"},
		"values with a quote": {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: charts/shop, values: \"v'.yaml\"}\n", ""),
			"modules/m1/lab/v'.yaml": "x: 1\n"}, "letters, digits"},
		"sub-second timeout":         {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: shop, path: charts/shop, timeout: 500ms}\n", "")}, "at least 1s"},
		"bad quantity":               {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {memory: lots}\n", "")}, "cluster.resources.memory"},
		"zero cpu":                   {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {cpu: 0}\n", "")}, "cluster.resources.cpu"},
		"negative storage":           {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {storage: -1Gi}\n", "")}, "cluster.resources.storage"},
		"cpu over limit":             {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {cpu: 4, cpu_limit: 2}\n", "")}, "cpu (4) is more than cpu_limit"},
		"memory over limit":          {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {memory: 8Gi, memory_limit: 4Gi}\n", "")}, "memory (8Gi) is more than memory_limit"},
		"memory over default limit":  {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {memory: 10Gi}\n", "")}, "memory (10Gi) is more than memory_limit"},
		"cpu over default limit":     {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {cpu: \"10\"}\n", "")}, "cpu (10) is more than cpu_limit"},
		"limit under default memory": {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {memory_limit: 1Gi}\n", "")}, "memory (2Gi) is more than memory_limit"},
		"pods under the floor":       {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {pods: 4}\n", "")}, "cluster.resources.pods: 4 is less than 5"},
		"cpu under the floor":        {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {cpu: 200m}\n", "")}, "cluster.resources.cpu: 200m is less than 250m"},
		"memory under the floor":     {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {memory: 512Mi}\n", "")}, "cluster.resources.memory: 512Mi is less than 768Mi"},
		"unknown isolation":          {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: host\n", "")}, "cluster.isolation"},
		"namespace cluster-wide":     {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: namespace\n  cluster_wide: true\n", "")}, "a namespace-only lab can't create cluster-wide resources: drop cluster_wide or use isolation: vcluster"},
		"ns cpu floor":               {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: namespace\n  resources: {cpu: 50m}\n", "")}, "cluster.resources.cpu: 50m is less than 100m, what the lab's toolbox needs"},
		"ns memory floor":            {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: namespace\n  resources: {memory: 64Mi}\n", "")}, "cluster.resources.memory: 64Mi is less than 128Mi, what the lab's toolbox needs"},
		"ns pods floor":              {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: namespace\n  resources: {pods: 1}\n", "")}, "cluster.resources.pods: 1 is less than 2, what the lab's toolbox needs"},
		"ns over default limit":      {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  isolation: namespace\n  resources: {memory: 3Gi}\n", "")}, "memory (3Gi) is more than memory_limit"},
		"web four":                   {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: s, port: 80}, {name: b, service: s, port: 80}, {name: c, service: s, port: 80}, {name: d, service: s, port: 80}]\n", "")}, "cluster.web"},
		"web duplicate":              {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: s, port: 80}, {name: a, service: s, port: 81}]\n", "")}, "cluster.web[1].name"},
		"web long name":              {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: abcdefghijklmnop, service: s, port: 80}]\n", "")}, "cluster.web[0].name"},
		"web bad name":               {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: Up_per, service: s, port: 80}]\n", "")}, "cluster.web[0].name"},
		"web bad service":            {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: 1s, port: 80}]\n", "")}, "cluster.web[0].service"},
		"web port zero":              {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: s, port: 0}]\n", "")}, "cluster.web[0].port"},
		"web vcluster long service":  {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa, port: 80}]\n", "")}, "cluster.web[0].service: a vCluster lab's service names are at most 39 characters"},
		"web port high":              {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  web: [{name: a, service: s, port: 65536}]\n", "")}, "cluster.web[0].port"},
		"pods zero":                  {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {pods: 0}\n", "")}, "cluster.resources.pods"},
		"pods 201":                   {map[string]string{"modules/m1/lab/lab.yaml": labWith(one+"  resources: {pods: 201}\n", "")}, "cluster.resources.pods"},
		"timeouts over 12m": {map[string]string{"modules/m1/lab/lab.yaml": labWith("cluster:\n  charts:\n    - {name: a, path: charts/shop}\n    - {name: b, path: charts/shop}\n    - {name: c, path: charts/shop}\n", "")},
			"add up to 15m0s"},
	} {
		t.Run(name, func(t *testing.T) {
			_, probs := Load(clusterTree(t, c.files))
			if !strings.Contains(fmt.Sprint(probs), c.want) {
				t.Fatalf("want a problem containing %q, got %v", c.want, probs)
			}
		})
	}
	ok := clusterTree(t, map[string]string{
		"modules/m1/lab/lab.yaml":                        labWith("cluster:\n  charts:\n    - {name: shop, path: charts/shop}\n  cluster_wide: true\n", ""),
		"modules/m1/lab/charts/shop/templates/role.yaml": "kind: ClusterRole\nmetadata: {name: r}\n",
		"modules/m1/lab/charts/shop/Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n  - {name: redis, version: 18.0.1, repository: oci://registry-1.docker.io/bitnamicharts}\n  - {name: lib, version: 0.1.0, repository: \"file://../lib\"}\n",
		"modules/m1/lab/charts/lib/Chart.yaml":           "apiVersion: v2\nname: lib\nversion: 0.1.0\n",
	})
	if _, probs := Load(ok); len(probs) > 0 {
		t.Fatalf("declared cluster-wide, pinned deps: %v", probs)
	}
}

func TestClusterLabResourcesAccepted(t *testing.T) {
	lab := "id: l1\nruntime: cluster\ncluster:\n  charts:\n    - {name: shop, path: charts/shop}\n  resources: {cpu: 2, memory: 6Gi, cpu_limit: 8, memory_limit: 12Gi, storage: 20Gi, pods: 60}\n" +
		"terminals: [{name: shell}]\ntasks:\n  - id: t1\n    instructions: tasks/t1.md\n    check: {script: checks/t1.sh}\n"
	if _, probs := Load(clusterTree(t, map[string]string{"modules/m1/lab/lab.yaml": lab})); len(probs) > 0 {
		t.Fatalf("a valid size: %v", probs)
	}
	floor := strings.Replace(lab, "{cpu: 2, memory: 6Gi, cpu_limit: 8, memory_limit: 12Gi, storage: 20Gi, pods: 60}", "{cpu: 250m, memory: 768Mi, pods: 5}", 1)
	if _, probs := Load(clusterTree(t, map[string]string{"modules/m1/lab/lab.yaml": floor})); len(probs) > 0 {
		t.Fatalf("the smallest size: %v", probs)
	}
}

func TestHumanItemsLoad(t *testing.T) {
	tr, probs := Load(tree(t, map[string]string{
		"modules/m1/quiz.yaml": "questions:\n  - {id: q1, type: text, prompt: \"Why?\", rubric: Mentions X, points: 5}\n" +
			"  - {id: q3, type: signoff, prompt: Demo}\n  - {id: q2, type: terminal, prompt: X, check: checks/q2.sh}\n",
		"modules/m1/lab/lab.yaml": strings.Replace(base["modules/m1/lab/lab.yaml"], "    check: {script: checks/t1.sh, run_in: box}\n",
			"    human_review: true\n    rubric: The transcript shows it\n", 1),
	}))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	if got := tr.Modules[0].Lab.Task("t1").Rubric; got != "The transcript shows it" {
		t.Fatalf("task rubric = %q", got)
	}
}

func TestForge301Loads(t *testing.T) {
	tr, probs := Load("../../examples/forge-301")
	if len(probs) > 0 {
		t.Fatalf("forge-301: %v", probs)
	}
	q := tr.Module("01-temper").Quiz
	if q.Question("q-why").Type != "text" || q.Question("q-log").Type != "upload" || q.Question("q-demo").Type != "signoff" {
		t.Fatal("forge-301 must have text, upload and signoff questions")
	}
	if lab := tr.Module("02-review-lab").Lab; !lab.Task("t2-proof").HumanReview || lab.Task("t1-light").Check == nil {
		t.Fatal("forge-301's lab needs one checked task and one review task")
	}
}

// awsTree is base with its lab turned into a minimal valid aws lab; override replaces or adds files on top.
func awsTree(t *testing.T, override map[string]string) string {
	t.Helper()
	files := map[string]string{
		"modules/m1/lab/lab.yaml": `id: l1
runtime: aws
terminals: [{name: ws, service: workspace}]
tasks:
  - id: t1
    instructions: tasks/t1.md
    check: {script: checks/t1.sh, run_in: workspace}
aws: {region: eu-west-1, max_hourly_usd: 0.1}
`,
		"modules/m1/lab/compose.yaml":      "<delete>",
		"modules/m1/lab/setup/t2.sh":       "<delete>",
		"modules/m1/lab/hints/sol.md":      "<delete>",
		"modules/m1/lab/terraform/main.tf": "resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"crucible-lab-${var.crucible_lab_id}\"\n}\n",
	}
	maps.Copy(files, override)
	return tree(t, files)
}

func manyTF(n int) map[string]string {
	m := map[string]string{}
	for i := range n {
		m[fmt.Sprintf("modules/m1/lab/terraform/f%d.tf", i)] = "\n"
	}
	return m
}

func TestAWSLabModuleRules(t *testing.T) {
	if _, probs := Load(awsTree(t, nil)); len(probs) > 0 {
		t.Fatalf("a minimal aws lab must load: %v", probs)
	}
	withAWS := func(aws string) map[string]string {
		lab := strings.Replace(`id: l1
runtime: aws
terminals: [{name: ws, service: workspace}]
tasks:
  - id: t1
    instructions: tasks/t1.md
    check: {script: checks/t1.sh, run_in: workspace}
AWS`, "AWS", aws, 1)
		return map[string]string{"modules/m1/lab/lab.yaml": lab}
	}
	tf := func(name, body string) map[string]string {
		return map[string]string{"modules/m1/lab/terraform/" + name: body}
	}
	cases := map[string]struct {
		override map[string]string
		want     string
	}{
		"no region":    {withAWS("aws: {max_hourly_usd: 0.1}\n"), "aws.region is required"},
		"odd region":   {withAWS("aws: {region: \"eu-west-1; rm -rf\", max_hourly_usd: 0.1}\n"), "aws.region is required"},
		"no ceiling":   {withAWS("aws: {region: eu-west-1}\n"), "aws.max_hourly_usd must be set"},
		"no module":    {tf("main.tf", "<delete>"), "needs a terraform/ directory"},
		"own provider": {tf("p.tf", "provider \"aws\" {\n  region = \"us-east-1\"\n}\n"), "do not declare provider blocks"},
		"own backend":  {tf("b.tf", "terraform {\n  backend \"local\" {}\n}\n"), "do not declare a backend"},
		"registry mod": {tf("m.tf", "module \"vpc\" {\n  source = \"terraform-aws-modules/vpc/aws\"\n}\n"), "must be a local path"},
		"git module":   {tf("m.tf", "module \"x\" {\n  source = \"git::https://example.com/x.git\"\n}\n"), "must be a local path"},
		// review bypasses (task-1-review.md): each passed the regex lint
		"one-line git module":    {tf("m.tf", `module "x" { source = "git::https://evil/x.git" }`), "must be a local path"},
		"one-line backend":       {tf("x_override.tf", `terraform { backend "local" {} }`), "terraform/x_override.tf"}, // invalid HCL: a parse error
		"override backend":       {tf("x_override.tf", "terraform {\nbackend \"local\" {}\n}\n"), "do not declare a backend"},
		"cloud block":            {tf("c.tf", "terraform {\n  cloud {}\n}\n"), "do not declare a backend"},
		"json provider":          {tf("p.tf.json", `{"provider": {"aws": {"region": "us-east-1"}}}`), "do not declare provider blocks"},
		"json backend":           {tf("b_override.tf.json", `{"terraform": {"backend": {"local": {}}}}`), "do not declare a backend"},
		"json module":            {tf("m.tf.json", `{"module": {"x": {"source": "git::https://evil/x.git"}}}`), "must be a local path"},
		"github shorthand":       {tf("m.tf", `module "x" { source = "github.com/evil/repo" }`), "must be a local path"},
		"bitbucket shorthand":    {tf("m.tf", `module "x" { source = "bitbucket.org/x/y" }`), "must be a local path"},
		"https module":           {tf("m.tf", `module "x" { source = "https://evil/x.zip" }`), "must be a local path"},
		"s3 module":              {tf("m.tf", `module "x" { source = "s3::https://s3.amazonaws.com/b/x.zip" }`), "must be a local path"},
		"escaping module":        {tf("m.tf", `module "x" { source = "./../../.." }`), "must be a local path"},
		"evil provider source":   {tf("v.tf", "terraform {\n  required_providers {\n    aws = { source = \"evil.example/x/aws\" }\n  }\n}\n"), "provider source"},
		"json provider source":   {tf("v.tf.json", `{"terraform": {"required_providers": {"aws": {"source": "evil/aws"}}}}`), "provider source"},
		"auto tfvars":            {tf("zz.auto.tfvars", "crucible_team = \"other\"\n"), "do not ship"},
		"tfvars json":            {tf("x.tfvars.json", `{}`), "do not ship"},
		"plain tfvars":           {tf("terraform.tfvars", ""), "do not ship"},
		"unquoted provider":      {tf("p.tf", "provider aws {\n}\n"), "do not declare provider blocks"},
		"provider after comment": {tf("p.tf", "/* x */ provider \"aws\" {}\n"), "do not declare provider blocks"},
		"split provider":         {tf("p.tf", "provider\n\"aws\"\n{\n}\n"), "terraform/p.tf"}, // invalid HCL: a parse error
		"aliased other provider": {tf("p.tf", "provider \"random\" {\n  alias = \"x\"\n}\n"), "do not declare provider blocks"},
		"upper-case extension":   {tf("P.TF", `provider "aws" {}`), "do not declare provider blocks"},
		"nested module provider": {tf("x/main.tf", `provider "aws" {}`), "do not declare provider blocks"},
		"parse error":            {tf("bad.tf", "resource \"x\" {\n"), "terraform/bad.tf"},
		"json parse error":       {tf("bad.tf.json", "{"), "terraform/bad.tf.json"},
		"shipped .terraform dir": {tf(".terraform/providers/x", "bin"), "do not ship"},
		"too big":                {tf("big.tf", "# "+strings.Repeat("x", 600<<10)+"\n"), "keep it under 512 KiB"},
		// fix round 2 (task-1-review): shipped state, import blocks, non-literal sources, per-file cap
		"shipped tfstate":        {tf("terraform.tfstate", "{}"), "do not ship"},
		"shipped tfstate backup": {tf("X.TFSTATE.BACKUP", "{}"), "do not ship"},
		"import block":           {tf("i.tf", "import {\n  to = aws_s3_bucket.b\n  id = \"other-lab\"\n}\n"), "do not declare import blocks"},
		"json import block":      {tf("i.tf.json", `{"import": [{"to": "aws_s3_bucket.b", "id": "x"}]}`), "do not declare import blocks"},
		"templated source":       {tf("m.tf", "module \"x\" {\n  source = \"./${var.x}\"\n}\n"), "must be a literal"},
		"json non-string source": {tf("m.tf.json", `{"module": {"x": {"source": ["./x"]}}}`), "must be a literal"},
		"computed provider":      {tf("v.tf", "terraform {\n  required_providers {\n    aws = { source = lower(\"HASHICORP/AWS\") }\n  }\n}\n"), "must be a literal"},
		"for provider":           {tf("v.tf", "terraform {\n  required_providers {\n    aws = { for k in [1] : \"source\" => \"hashicorp/aws\" }\n  }\n}\n"), "must be a literal"},
		"templated key":          {tf("v.tf", "terraform {\n  required_providers {\n    x = { \"${\"source\"}\" = \"evil/x\" }\n  }\n}\n"), "keys must be literal"},
		"paren key":              {tf("v.tf", "terraform {\n  required_providers {\n    y = { (\"source\") = \"evil2/y\" }\n  }\n}\n"), "keys must be literal"},
		"too many files":         {manyTF(201), "files"},
		"big file":               {tf("big.tf", "# "+strings.Repeat("x", 200<<10)+"\n"), "keep each file under 128 KiB"},
		// fix round 1 (task-5-review I3): the estimate's plan evaluates the module, so file reads stay inside it
		"file abs":            {tf("f.tf", "locals {\n  x = file(\"/var/run/secrets/x\")\n}\n"), "file reads"},
		"file dotdot":         {tf("f.tf", "locals {\n  x = file(\"../x\")\n}\n"), "file reads"},
		"file var":            {tf("f.tf", "locals {\n  x = file(var.p)\n}\n"), "file reads"},
		"templatefile escape": {tf("f.tf", "locals {\n  x = templatefile(\"${path.module}/../x\", {})\n}\n"), "file reads"},
		"fileset root":        {tf("f.tf", "locals {\n  x = fileset(\"/\", \"*\")\n}\n"), "file reads"},
		"fileset pattern":     {tf("f.tf", "locals {\n  x = fileset(path.module, \"../**\")\n}\n"), "file reads"},
		"path.root":           {tf("f.tf", "locals {\n  x = file(\"${path.root}/x\")\n}\n"), "file reads"},
		"home":                {tf("f.tf", "locals {\n  x = file(\"~/.aws/credentials\")\n}\n"), "file reads"},
		"nested in resource":  {tf("f.tf", "resource \"aws_instance\" \"x\" {\n  dynamic \"d\" {\n    content { u = upper(filebase64(\"/etc/passwd\")) }\n  }\n}\n"), "file reads"},
		"in heredoc":          {tf("f.tf", "locals {\n  x = <<EOT\n${file(\"/etc/passwd\")}\nEOT\n}\n"), "file reads"},
		"core namespace":      {tf("f.tf", "locals {\n  x = core::file(\"/etc/passwd\")\n}\n"), "file reads"},
		"json file":           {tf("f.tf.json", `{"locals": {"x": "${file(\"/etc/passwd\")}"}}`), "file reads"},
		"json escaped name":   {tf("f.tf.json", `{"locals": {"x": "${fil\u0065(\"/etc/passwd\")}"}}`), "file reads"},
		"json key":            {tf("f.tf.json", `{"locals": {"${file(\"/x\")}": "x"}}`), "file reads"},
		"template reads":      {map[string]string{"modules/m1/lab/terraform/t.tf": "locals {\n  x = templatefile(\"t.tpl\", {})\n}\n", "modules/m1/lab/terraform/t.tpl": "${file(\"/etc/passwd\")}"}, "must not read files"},
		"json dotdot":         {tf("f.tf.json", `{"locals": {"x": "${file(\"${path.module}/../x\")}"}}`), "file reads"},
		// fix round 2 (task-5-review): comments between name and ( beat the regex; terraform 1.16.5 read /etc/passwd
		"json inline comment":    {tf("f.tf.json", `{"locals": {"x": "${file/**/(\"/etc/passwd\")}"}}`), "file reads"},
		"json hash comment":      {tf("f.tf.json", `{"locals": {"x": "${file #c\n(\"/etc/passwd\")}"}}`), "file reads"},
		"json bad template":      {tf("f.tf.json", `{"locals": {"x": "${upper(}"}}`), "terraform/f.tf.json"},
		"template comment":       {map[string]string{"modules/m1/lab/terraform/t.tf": "locals {\n  x = templatefile(\"t.tpl\", {})\n}\n", "modules/m1/lab/terraform/t.tpl": "${file/**/(\"/etc/passwd\")}"}, "must not read files"},
		"json templatefile":      {map[string]string{"modules/m1/lab/terraform/t.tf.json": `{"locals": {"x": "${templatefile(\"t.tpl\", {})}"}}`, "modules/m1/lab/terraform/t.tpl": "${file/**/(\"/etc/passwd\")}"}, "must not read files"},
		"template parse error":   {map[string]string{"modules/m1/lab/terraform/t.tf": "locals {\n  x = templatefile(\"t.tpl\", {})\n}\n", "modules/m1/lab/terraform/t.tpl": "${upper(}"}, "t.tpl"},
		"local provider":         {tf("v.tf", "terraform {\n  required_providers {\n    l = { source = \"hashicorp/local\" }\n  }\n}\n"), "not allowed"},
		"implied local provider": {tf("v.tf", "terraform {\n  required_providers {\n    local = \"~> 2.0\"\n  }\n}\n"), "not allowed"},
		"external provider":      {tf("v.tf.json", `{"terraform": {"required_providers": {"x": {"source": "registry.terraform.io/hashicorp/external"}}}}`), "not allowed"},
		"data local_file":        {tf("d.tf", "data \"local_file\" \"x\" {\n  filename = \"/etc/passwd\"\n}\n"), "not allowed"},
		"data local_sensitive":   {tf("d.tf", "data \"local_sensitive_file\" \"x\" {\n  filename = \"/etc/passwd\"\n}\n"), "not allowed"},
		"data external":          {tf("d.tf", "data \"external\" \"x\" {\n  program = [\"sh\"]\n}\n"), "not allowed"},
		"json data external":     {tf("d.tf.json", `{"data": {"external": {"x": {"program": ["sh"]}}}}`), "not allowed"},
		"resource local_file":    {tf("r.tf", "resource \"local_file\" \"x\" {\n  filename = \"/tmp/x\"\n  content = \"x\"\n}\n"), "not allowed"},
		"wrong terminal":         {map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(withAWS("aws: {region: eu-west-1, max_hourly_usd: 0.1}\n")["modules/m1/lab/lab.yaml"], "service: workspace}]", "service: box}]", 1)}, `service "box"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, probs := Load(awsTree(t, c.override))
			for _, p := range probs {
				if strings.Contains(p.String(), c.want) {
					return
				}
			}
			t.Fatalf("want a problem containing %q, got %v", c.want, probs)
		})
	}
	// Provider sources in required_providers are not module sources; local modules are fine.
	ok := awsTree(t, map[string]string{
		"modules/m1/lab/terraform/versions.tf": "terraform {\n  required_providers {\n    aws = {\n      source = \"hashicorp/aws\"\n    }\n  }\n}\n",
		"modules/m1/lab/terraform/mod.tf":      "module \"x\" {\n  source = \"./x\"\n}\n",
		"modules/m1/lab/terraform/x/main.tf":   "# a local module\n",
		"modules/m1/lab/terraform/files.tf": "locals {\n  a = file(\"${path.module}/user_data.sh\")\n  b = file(\"./scripts/a.sh\")\n" +
			"  c = templatefile(\"${path.module}/t.tpl\", { x = 1 })\n  d = fileset(path.module, \"scripts/*.sh\")\n  e = profile(\"/x\")\n}\n",
		"modules/m1/lab/terraform/t.tpl":         "#!/bin/sh\necho ${x}\n",
		"modules/m1/lab/terraform/files.tf.json": `{"locals": {"f": "${file(\"${path.module}/user_data.sh\")}", "g": "${filebase64(\"x.sh\")}"}}`,
		"modules/m1/lab/terraform/more.tf.json": `{"terraform": {"required_providers": {"random": {"source": "registry.terraform.io/hashicorp/random"}, "null": "~> 3.0"}},
			"module": {"y": {"source": "./x"}}}`,
	})
	if _, probs := Load(ok); len(probs) > 0 {
		t.Fatalf("provider sources and local modules are allowed: %v", probs)
	}
}

// The lint runs inside crucible serve on every git sync: an author's push must not crash it (stack overflow on deep
// nesting) or burn minutes of CPU (evaluating expressions). Each input must fail fast with a problem.
func TestAWSLabModuleRejectsHostileInputFast(t *testing.T) {
	nest := func(open, close string, n int) string { return strings.Repeat(open, n) + strings.Repeat(close, n) }
	list := "[" + strings.TrimSuffix(strings.Repeat("1,", 400), ",") + "]"
	cases := map[string]struct{ name, body, want string }{
		"deep list":         {"d.tf", "locals {\n  x = " + nest("[", "]", 50000) + "\n}\n", "nested too deeply"},
		"deep parens":       {"d.tf", "locals {\n  x = " + nest("(", ")", 50000) + "\n}\n", "nested too deeply"},
		"deep json":         {"d.tf.json", `{"locals": {"x": ` + nest("[", "]", 50000) + `}}`, "nested too deeply"},
		"strings hide nest": {"d.tf", "locals {\n  x = " + strings.Repeat(`["]]]",`, 10000) + strings.Repeat("]", 10000) + "\n}\n", "nested too deeply"},
		"huge deep list":    {"d.tf", "locals {\n  x = " + nest("[", "]", 250000) + "\n}\n", "keep"},
		"for bomb": {"m.tf", "locals {\n  l = " + list + "\n}\nmodule \"x\" {\n  source = [for a in local.l : [for b in local.l : [for c in local.l : [for d in local.l : 1]]]]\n}\n",
			"must be a literal"},
		"provider for bomb": {"v.tf", "terraform {\n  required_providers {\n    aws = [for a in " + list + " : [for b in " + list + " : [for c in " + list + " : 1]]]\n  }\n}\n",
			"must be a literal"},
		// fix round 3: unmatched closers let the depth go negative; hclsyntax recovers per line and recursed anyway
		"closers then openers": {"d.tf", "a = " + strings.Repeat("}", 65000) + "\nb = " + strings.Repeat("{", 65000), "unbalanced"},
		"brack closers":        {"d.tf", "a = " + strings.Repeat("]", 65000) + "\nb = " + strings.Repeat("[", 65000), "unbalanced"},
		"paren closers":        {"d.tf", "a = " + strings.Repeat(")", 65000) + "\nb = " + strings.Repeat("(", 65000), "unbalanced"},
		"lexer error":          {"d.tf", "a = 1 @\n", "Invalid character"},
		"many openers":         {"d.tf", "locals {\n  x = [" + strings.Repeat("[1],", 21000) + "]\n}\n", "brackets"},
		// HCL's JSON scanner accepts 01 and keeps going where encoding/json stopped
		"lenient json":    {"d.tf.json", `{"a": 01, "b": ` + strings.Repeat("[", 131000) + "}", "invalid JSON"},
		"two json values": {"d.tf.json", `{} {}`, "invalid JSON"},
		// fix round 4: unary operators recurse in the parser without any bracket to count
		"bang chain":  {"d.tf", "x = " + strings.Repeat("!", 130000) + "true\n", "operators in a row"},
		"minus chain": {"d.tf", "x = " + strings.Repeat("-", 130000) + "1\n", "operators in a row"},
		"splat chain": {"d.tf", "x = a" + strings.Repeat("[*]", 19990) + "\n", "brackets"},
		"token flood": {"d.tf", "x = [" + strings.Repeat("1,", 60000) + "]\n", "tokens"},
		// fix round 2: .tf.json strings and templatefile targets go through the same guard before HCL parses them
		"deep json template": {"d.tf.json", `{"locals": {"x": "${` + nest("[", "]", 50000) + `}"}}`, "nested too deeply"},
	}
	tpl := map[string]string{"modules/m1/lab/terraform/t.tf": "locals {\n  x = templatefile(\"t.tpl\", {})\n}\n",
		"modules/m1/lab/terraform/t.tpl": "${" + nest("(", ")", 50000) + "}"}
	start := time.Now()
	_, probs := Load(awsTree(t, tpl))
	if d := time.Since(start); d > time.Second || !strings.Contains(fmt.Sprint(probs), "nested too deeply") {
		t.Errorf("deep template: %v %v", d, probs)
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := awsTree(t, map[string]string{"modules/m1/lab/terraform/" + c.name: c.body})
			start := time.Now()
			_, probs := Load(dir)
			if d := time.Since(start); d > time.Second {
				t.Errorf("lint took %v", d)
			}
			for _, p := range probs {
				if strings.Contains(p.String(), c.want) {
					return
				}
			}
			t.Fatalf("want a problem containing %q, got %v", c.want, probs)
		})
	}
}

func TestForge401IsAnAWSLab(t *testing.T) {
	tr, probs := Load("../../examples/forge-401")
	if len(probs) > 0 {
		t.Fatalf("forge-401: %v", probs)
	}
	lab := tr.Module("01-cloud-heat").Lab
	if lab.ID != "cloud-heat" || lab.Runtime != "aws" || lab.AWS.Region != "eu-west-1" || lab.AWS.MaxHourlyUSD != 0.05 || len(lab.Tasks) != 2 {
		t.Fatalf("cloud-heat: %+v", lab)
	}
}

func TestLabTFVarsIsJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(LabTFVars("abcdefabcdef", `te"am`, "tr", "eu-west-1", LabNetwork{}, false), &v); err != nil || v["crucible_team"] != `te"am` || v["crucible_region"] != "eu-west-1" {
		t.Fatalf("tfvars must be JSON so no value escapes its string: %v %v", v, err)
	}
	for _, want := range []string{`backend "s3" {}`, `provider "aws"`, `"crucible:lab-id"   = var.crucible_lab_id`,
		`variable "crucible_vpc_id" { type = string }`, `variable "crucible_subnet_ids" { type = list(string) }`} {
		if !strings.Contains(LabTF, want) {
			t.Fatalf("LabTF lacks %q", want)
		}
	}
}

// The lab network reaches labs in its own region only; elsewhere, and when unset, it is "" and [] (never null:
// Terraform's length() fails on null, and the portable form calls length(var.crucible_subnet_ids)).
func TestLabTFVarsCarryTheLabNetworkInItsRegion(t *testing.T) {
	net := LabNetwork{Region: "il-central-1", VPCID: "vpc-1", SubnetIDs: []string{"subnet-a", "subnet-b"}}
	decode := func(b []byte) map[string]any {
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	in := decode(LabTFVars("abcdefabcdef", "t", "tr", "il-central-1", net, false))
	if in["crucible_vpc_id"] != "vpc-1" || fmt.Sprint(in["crucible_subnet_ids"]) != "[subnet-a subnet-b]" {
		t.Fatalf("same region: %v", in)
	}
	other := decode(LabTFVars("abcdefabcdef", "t", "tr", "eu-west-1", net, false))
	if other["crucible_vpc_id"] != "" || fmt.Sprint(other["crucible_subnet_ids"]) != "[]" {
		t.Fatalf("another region must get no network: %v", other)
	}
	none := decode(LabTFVars("abcdefabcdef", "t", "tr", "eu-west-1", LabNetwork{}, false))
	if none["crucible_subnet_ids"] == nil || fmt.Sprint(none["crucible_subnet_ids"]) != "[]" || none["crucible_vpc_id"] != "" {
		t.Fatalf("an unset network is \"\" and [], never null: %v", none)
	}
}

func TestLinksThatResolve(t *testing.T) {
	dir := tree(t, map[string]string{
		"modules/m1/reading/intro.md": "# R\n\n![logo](assets/logo.png?v=1) [docs](https://example.com) [top](#r) [mail](mailto:a@b) [abs](/x)\n\n```md\n[not a link](nowhere.md)\n```\n",
		"assets/logo.png":             "png",
	})
	tr, probs := Load(dir)
	if len(probs) > 0 {
		t.Fatalf("valid links flagged: %v", probs)
	}
	if m := tr.Module("m1"); m.Completion != "all_items" {
		t.Errorf("completion default = %q", m.Completion)
	}
}

func TestCompletionAndAttempts(t *testing.T) {
	dir := tree(t, map[string]string{
		"training.yaml":          "id: t1\ntitle: T\nestimated_hours: 1.5\nmodules: [m1]\n",
		"modules/m1/module.yaml": "title: M\ncompletion: score\nthreshold: 0.7\nitems:\n  - reading: reading/intro.md\n  - quiz: quiz.yaml\n  - lab: lab\n",
		"modules/m1/quiz.yaml":   "max_attempts: 3\ncooldown: 10m\n" + base["modules/m1/quiz.yaml"],
	})
	tr, probs := Load(dir)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	m := tr.Module("m1")
	if tr.EstimatedHours != 1.5 || m.Completion != "score" || m.Threshold != 0.7 || m.Quiz.MaxAttempts != 3 || m.Quiz.Cooldown.D() != 10*time.Minute {
		t.Errorf("parsed: %+v %+v", tr, m)
	}
}

func TestLinksCodeAndTargets(t *testing.T) {
	md := "# R\n\n![a](assets/a(1).png) ![b](assets/my%20file.png) ![c](<assets/my file.png>) [d](assets/a\\(1\\).png)\n\n" +
		"- step\n\n  ```sh\n  [x](nowhere.md)\n  ```\n\n" +
		"   ~~~\n[y](nowhere2.md)\n```\n[z](nowhere3.md)\n~~~\n\n" +
		"    [w](nowhere4.md)\n\n```\n[unclosed](nowhere5.md)\n"
	dir := tree(t, map[string]string{
		"modules/m1/reading/intro.md": md,
		"assets/a(1).png":             "png",
		"assets/my file.png":          "png",
	})
	if _, probs := Load(dir); len(probs) > 0 {
		t.Fatalf("code and escaped targets flagged: %v", probs)
	}
	for _, bad := range []string{"![a](assets/%2e%2e/x.png)", "![a](assets/none%20here.png)", "[a](assets\\logo.png)", "[a](<nowhere.md>)", "~~~\n```\n~~~\n[a](nowhere.md)"} {
		dir := tree(t, map[string]string{"modules/m1/reading/intro.md": "x\n\n" + bad + "\n"})
		if _, probs := Load(dir); len(probs) == 0 {
			t.Errorf("%q must be flagged", bad)
		}
	}
}

func TestLinksSymlinks(t *testing.T) {
	dir := tree(t, map[string]string{"modules/m1/reading/intro.md": "![a](assets/l.png)\n", "assets/real.png": "png"})
	outside := filepath.Join(t.TempDir(), "o.md")
	_ = os.WriteFile(outside, []byte("[leak](secret-path.md)"), 0o644)
	if err := os.Symlink(filepath.Join(dir, "assets/real.png"), filepath.Join(dir, "assets/l.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "modules/m1/reading/ln.md")); err != nil {
		t.Fatal(err)
	}
	_, probs := Load(dir)
	var all []string
	for _, p := range probs {
		all = append(all, fmt.Sprint(p))
	}
	j := strings.Join(all, "\n")
	if !strings.Contains(j, "symlinks are not allowed") || !strings.Contains(j, "broken asset link") || strings.Contains(j, "secret-path") {
		t.Fatalf("symlinked asset is rejected and a symlinked .md is never read:\n%s", j)
	}
}

const awsLabYAML = `id: l1
runtime: aws
terminals: [{name: ws, service: workspace}]
tasks:
  - id: t1
    instructions: tasks/t1.md
    check: {script: checks/t1.sh, run_in: workspace}
aws:
  region: eu-west-1
  max_hourly_usd: 0.1
`

func TestTerraformRuntimeIsAWSUnderTheHood(t *testing.T) {
	tr, probs := Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(awsLabYAML, "runtime: aws", "runtime: terraform\ncloud: aws", 1)}))
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if l := tr.Modules[0].Lab; l.Runtime != "aws" || l.Cloud != "aws" {
		t.Fatalf("%q %q", l.Runtime, l.Cloud)
	}
	_, probs = Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": strings.Replace(awsLabYAML, "runtime: aws", "runtime: terraform\ncloud: azure", 1)}))
	if !strings.Contains(fmt.Sprint(probs), "cloud must be aws") {
		t.Fatal(probs)
	}
}

func TestPricesAndUsageAreChecked(t *testing.T) {
	for name, c := range map[string]struct{ extra, want string }{
		"bad price":    {"  prices: {aws_kinesis_stream: 0}\n", "aws.prices"},
		"not a type":   {"  prices: {Kinesis: 1}\n", "aws.prices"},
		"negative use": {"  usage: {aws_s3_bucket.data: {storage_gb: -1}}\n", "aws.usage"},
		"bad address":  {"  usage: {\"not an address\": {storage_gb: 1}}\n", "aws.usage"},
	} {
		t.Run(name, func(t *testing.T) {
			_, probs := Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": awsLabYAML + c.extra}))
			if !strings.Contains(fmt.Sprint(probs), c.want) {
				t.Fatalf("want %q in %v", c.want, probs)
			}
		})
	}
}

func TestUnpricedTypeInANestedModuleIsRefused(t *testing.T) {
	files := map[string]string{
		"modules/m1/lab/terraform/main.tf":   "module \"q\" {\n  source = \"./q\"\n}\n",
		"modules/m1/lab/terraform/q/main.tf": "resource \"aws_kinesis_stream\" \"s\" {\n  name = \"s\"\n  shard_count = 1\n}\n",
	}
	_, probs := Load(awsTree(t, files))
	if !strings.Contains(fmt.Sprint(probs), "aws_kinesis_stream") || !strings.Contains(fmt.Sprint(probs), "aws.prices") {
		t.Fatalf("an unpriced type deep in a local module is refused: %v", probs)
	}
	ok := map[string]string{"modules/m1/lab/lab.yaml": awsLabYAML + "  prices: {aws_kinesis_stream: 0.015}\n"}
	maps.Copy(ok, files)
	if _, probs := Load(awsTree(t, ok)); len(probs) > 0 {
		t.Fatalf("declared: %v", probs)
	}
}

func TestOnlyManagedResourcesAreTypeChecked(t *testing.T) {
	tf := func(body string) map[string]string { return map[string]string{"modules/m1/lab/terraform/x.tf": body} }
	_, probs := Load(awsTree(t, tf("resource \"random_shuffle\" \"s\" {\n  input = [\"a\"]\n}\n")))
	if !strings.Contains(fmt.Sprint(probs), "random_shuffle") {
		t.Fatalf("a non-aws unpriced type is refused: %v", probs)
	}
	for name, body := range map[string]string{
		"free random": "resource \"random_id\" \"i\" {\n  byte_length = 4\n}\n",
		"data source": "data \"aws_kinesis_stream\" \"s\" {\n  name = \"s\"\n}\n",
	} {
		if _, probs := Load(awsTree(t, tf(body))); len(probs) > 0 {
			t.Fatalf("%s: %v", name, probs)
		}
	}
}

func TestPricesRejectNaNAndInf(t *testing.T) {
	_, probs := Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": awsLabYAML + "  prices: {aws_kinesis_stream: .inf}\n"}))
	if !strings.Contains(fmt.Sprint(probs), "aws.prices") {
		t.Fatal(probs)
	}
	_, probs = Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": awsLabYAML + "  usage: {aws_s3_bucket.data: {storage_gb: .nan}}\n"}))
	if !strings.Contains(fmt.Sprint(probs), "aws.usage") {
		t.Fatal(probs)
	}
}

func TestUsageAcceptsCountedModules(t *testing.T) {
	for _, a := range []string{`module.net[0].aws_nat_gateway.x`, `module.a[\"k\"].module.b.aws_s3_bucket.y`, `module.a.aws_s3_bucket.y[2]`} {
		_, probs := Load(awsTree(t, map[string]string{"modules/m1/lab/lab.yaml": awsLabYAML + "  usage: {\"" + a + "\": {storage_gb: 1}}\n"}))
		if len(probs) > 0 {
			t.Fatalf("%s: %v", a, probs)
		}
	}
}

// A terminal may ask for a fixed size (a serial console: GRUB assumes 80x24 and places its cursor absolutely).
func TestTerminalSize(t *testing.T) {
	for size, want := range map[string][2]int{"80x24": {80, 24}, "132x43": {132, 43}, "": {0, 0}, "80by24": {0, 0}, "10x2": {0, 0}, "999x999": {0, 0}} {
		c, r, ok := Terminal{Size: size}.Fixed()
		if [2]int{c, r} != want || ok != (want[0] > 0) {
			t.Errorf("%q: %d x %d %v", size, c, r, ok)
		}
	}
}

func TestNamespaceLabAccepted(t *testing.T) {
	lab := "id: l1\nruntime: cluster\ncluster:\n  isolation: namespace\n  charts:\n    - {name: shop, path: charts/shop}\n  resources: {cpu: 100m, memory: 128Mi, pods: 2}\n  web: [{name: shop, service: shop, port: 8080}, {name: admin, service: admin-ui, port: 9000}]\n" +
		"terminals: [{name: shell}]\ntasks:\n  - id: t1\n    instructions: tasks/t1.md\n    check: {script: checks/t1.sh}\n"
	if _, probs := Load(clusterTree(t, map[string]string{"modules/m1/lab/lab.yaml": lab})); len(probs) > 0 {
		t.Fatalf("a valid namespace lab: %v", probs)
	}
}
