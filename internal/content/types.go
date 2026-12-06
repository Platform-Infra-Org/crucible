// Package content loads and validates a training content repo (spec §4.2–4.5).
package content

import (
	"regexp"
	"strconv"

	"gopkg.in/yaml.v3"

	"crucible/internal/yamlx"
)

type Problem struct{ File, Msg string }

func (p Problem) String() string { return p.File + ": " + p.Msg }

type Training struct {
	ID             string    `yaml:"id"`
	Title          string    `yaml:"title"`
	Description    string    `yaml:"description"`
	Maintainers    []string  `yaml:"maintainers"`
	Progression    string    `yaml:"progression"` // linear | free
	EstimatedHours float64   `yaml:"estimated_hours" json:"estimated_hours"`
	ModuleIDs      []string  `yaml:"modules"`
	Modules        []*Module `yaml:"-"`
	Dir            string    `yaml:"-"`
}

type Module struct {
	ID         string              `yaml:"-"`
	Title      string              `yaml:"title"`
	Completion string              `yaml:"completion"` // all_items (default) | score
	Threshold  float64             `yaml:"threshold"`  // score only: 0 < t <= 1
	RawItems   []map[string]string `yaml:"items"`
	Items      []Item              `yaml:"-"`
	Quiz       *Quiz               `yaml:"-"`
	Lab        *Lab                `yaml:"-"`
	Dir        string              `yaml:"-"`
}

type Item struct {
	Kind  string `json:"kind"` // reading | quiz | lab
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"-"`
}

type Quiz struct {
	PassThreshold float64        `yaml:"pass_threshold"`
	MaxAttempts   int            `yaml:"max_attempts"` // 0 = unlimited
	Cooldown      yamlx.Duration `yaml:"cooldown"`     // 0 = none
	Questions     []*Question    `yaml:"questions"`
}

type Question struct {
	ID            string     `yaml:"id"`
	Type          string     `yaml:"type"` // single multi exact regex order match terminal | text upload signoff
	Prompt        string     `yaml:"prompt"`
	Options       []string   `yaml:"options"`
	Pairs         [][]string `yaml:"pairs"`
	Answer        yaml.Node  `yaml:"answer"`
	CaseSensitive bool       `yaml:"case_sensitive"`
	Points        float64    `yaml:"points"`
	Check         string     `yaml:"check"`  // terminal: script path relative to the module's lab dir
	RunIn         string     `yaml:"run_in"` // terminal: service; defaults to the first terminal's service
	Rubric        string     `yaml:"rubric"`
	Script        *Script    `yaml:"-"` // resolved from Check/RunIn by the lab loader
}

type Lab struct {
	ID          string         `yaml:"id"`
	Runtime     string         `yaml:"runtime"` // local | cluster | terraform | aws (aws = terraform on aws: write runtime: terraform with cloud: aws, or runtime: aws); Load turns terraform into its cloud
	Cloud       string         `yaml:"cloud"`   // runtime terraform: the cloud it runs on (aws)
	TTL         yamlx.Duration `yaml:"ttl"`     // 0 = use the program default
	IdleTimeout yamlx.Duration `yaml:"idle_timeout"`
	IdleWarning yamlx.Duration `yaml:"idle_warning"`
	TaskOrder   string         `yaml:"task_order"`
	HintCost    float64        `yaml:"hint_cost"`
	Compose     string         `yaml:"compose"`
	Terminals   []Terminal     `yaml:"terminals"`
	Setup       *Script        `yaml:"setup"`
	Tasks       []*Task        `yaml:"tasks"`
	AWS         *AWSConfig     `yaml:"aws"`
	Cluster     *ClusterLab    `yaml:"cluster"`
	Dir         string         `yaml:"-"`
}

type AWSConfig struct {
	Region       string                        `yaml:"region"`
	MaxHourlyUSD float64                       `yaml:"max_hourly_usd"`
	Prices       map[string]float64            `yaml:"prices"`     // resource type → USD per hour, for types Crucible can't price
	Usage        map[string]map[string]float64 `yaml:"usage"`      // resource address → usage attribute → monthly amount
	DirectSSH    bool                          `yaml:"direct_ssh"` // plain SSH: the workspace may reach TCP 22 on machines in the lab subnets, never the Crucible node; the lab security group must allow 22 from var.crucible_ssh_source_cidr (the node's address, where the workspace's traffic leaves from)
}

type Terminal struct {
	Name    string `yaml:"name" json:"name"`
	Service string `yaml:"service" json:"service"`
	// Size fixes the terminal at COLSxROWS (e.g. 80x24) instead of fitting the page: a serial console's GRUB assumes
	// 80x24 and places its cursor absolutely. Empty: the terminal fits its panel.
	Size string `yaml:"size" json:"size,omitempty"`
}

var terminalSize = regexp.MustCompile(`^([0-9]{2,3})x([0-9]{1,3})$`)

// Fixed is the terminal's fixed size, when Size names one in bounds (40-250 columns, 10-100 rows).
func (t Terminal) Fixed() (cols, rows int, ok bool) {
	m := terminalSize.FindStringSubmatch(t.Size)
	if m == nil {
		return 0, 0, false
	}
	cols, _ = strconv.Atoi(m[1])
	rows, _ = strconv.Atoi(m[2])
	if cols < 40 || cols > 250 || rows < 10 || rows > 100 {
		return 0, 0, false
	}
	return cols, rows, true
}

type Script struct {
	Script  string         `yaml:"script"`
	RunIn   string         `yaml:"run_in"`
	Timeout yamlx.Duration `yaml:"timeout"`
	Ready   []string       `yaml:"ready"` // cluster labs, checks only: these releases (or "all") must be ready
}

type Task struct {
	ID           string  `yaml:"id"`
	Instructions string  `yaml:"instructions"`
	Check        *Script `yaml:"check"`
	Setup        *Script `yaml:"setup"`
	Quiz         string  `yaml:"quiz"`
	Points       float64 `yaml:"points"`
	HumanReview  bool    `yaml:"human_review"`
	Rubric       string  `yaml:"rubric"` // human_review only: what the scorer looks for; never sent to trainees
	Hints        []*Hint `yaml:"hints"`
}

type Hint struct {
	Text string   `yaml:"text"`
	File string   `yaml:"file"`
	Cost *float64 `yaml:"cost"`
}

func (h *Hint) EffectiveCost(lab *Lab) float64 {
	if h.Cost != nil {
		return *h.Cost
	}
	return lab.HintCost
}

func (t *Training) Module(id string) *Module {
	for _, m := range t.Modules {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func (q *Quiz) Question(id string) *Question {
	for _, x := range q.Questions {
		if x.ID == id {
			return x
		}
	}
	return nil
}

func (l *Lab) Task(id string) *Task {
	for _, t := range l.Tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func IsHuman(questionType string) bool {
	return questionType == "text" || questionType == "upload" || questionType == "signoff"
}

// AssetTypes are the only files served from a training's assets/ (images and fonts).
var AssetTypes = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".ico": true, ".woff2": true}

// ToolboxService is the one place a cluster lab's terminals and scripts run: the agent's toolbox container.
const ToolboxService = "toolbox"

// ClusterLab is a runtime: cluster lab's charts, installed in order into the lab's namespace.
type ClusterLab struct {
	Charts      []ClusterChart `yaml:"charts"`
	ClusterWide bool           `yaml:"cluster_wide"`
	Resources   *LabResources  `yaml:"resources"`
	// Isolation is "" or "vcluster" (a virtual cluster per lab) or "namespace" (the lab's namespace on Crucible's cluster).
	Isolation string   `yaml:"isolation"`
	Web       []LabWeb `yaml:"web"`
}

// LabWeb offers one of the lab's services to the trainee's browser on Crucible's cluster.
type LabWeb struct {
	Name    string `yaml:"name"`
	Service string `yaml:"service"`
	Port    int    `yaml:"port"`
}

// NamespaceOnly reports whether the lab runs straight in its namespace, with no virtual cluster.
func (c *ClusterLab) NamespaceOnly() bool { return c != nil && c.Isolation == "namespace" }

// Namespace-only labs (spec 2026-12-06 §1.3): smaller defaults and floor, since there is no virtual cluster to feed.
var DefaultNamespaceLabResources = map[string]string{"cpu": "250m", "memory": "512Mi", "cpu_limit": "2", "memory_limit": "2Gi", "storage": "5Gi"}

// DefaultNamespaceLabPods is the pod count of a namespace lab that sets none.
const DefaultNamespaceLabPods = 10

var MinNamespaceLabResources = map[string]string{"cpu": "100m", "memory": "128Mi"}

const MinNamespaceLabPods = 2

// DefaultsFor returns the default sizes and pod count for a lab of the given kind.
func DefaultsFor(namespaceOnly bool) (map[string]string, int) {
	if namespaceOnly {
		return DefaultNamespaceLabResources, DefaultNamespaceLabPods
	}
	return DefaultLabResources, DefaultLabPods
}

// LabResources sizes a hosted cluster lab (spec 2026-12-01 §9). Anything left out takes the default. Pods is a pointer
// so that an explicit 0 can be refused rather than read as unset.
type LabResources struct {
	CPU         string `yaml:"cpu"`
	Memory      string `yaml:"memory"`
	CPULimit    string `yaml:"cpu_limit"`
	MemoryLimit string `yaml:"memory_limit"`
	Storage     string `yaml:"storage"`
	Pods        *int   `yaml:"pods"`
}

// DefaultLabResources are the sizes a lab gets for any field it leaves out (pods: DefaultLabPods).
// Three default labs fit beside Crucible on the default t3a.xlarge: 4000m − 500m system − 750m Crucible ≥ 3 × 750m.
var DefaultLabResources = map[string]string{"cpu": "750m", "memory": "2Gi", "cpu_limit": "8", "memory_limit": "8Gi", "storage": "10Gi"}

// DefaultLabPods is the pod count of a lab that sets none.
const DefaultLabPods = 40

// MinLabResources and MinLabPods are the least a lab may set: what its vCluster, the vCluster's CoreDNS and the
// toolbox need before the lab's own charts.
var MinLabResources = map[string]string{"cpu": "250m", "memory": "768Mi"}

const MinLabPods = 5

func (r *LabResources) field(name string) string {
	return map[string]string{"cpu": r.CPU, "memory": r.Memory, "cpu_limit": r.CPULimit, "memory_limit": r.MemoryLimit, "storage": r.Storage}[name]
}

// MaxLabPods is the most pods a lab may ask for.
const MaxLabPods = 200

type ClusterChart struct {
	Name    string         `yaml:"name"`
	Path    string         `yaml:"path"`
	Values  string         `yaml:"values"`
	Timeout yamlx.Duration `yaml:"timeout"`
}
