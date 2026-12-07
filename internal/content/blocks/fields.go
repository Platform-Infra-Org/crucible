// Package blocks describes the building blocks of a training repo. Fields documents every YAML key the content
// loader reads (the source of the editor's JSON Schema and hover text and of the Docs reference); catalog.go lists the
// blocks authors insert through forms. content.Load and lint stay the authority on validity: tests keep both in step.
package blocks

import "strings"

// Field describes one YAML key (in Fields) or one form input (in a catalog Block).
type Field struct {
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"` // form inputs: id | string | text | number | integer | bool | enum | list | ints | pairs | duration | module | task
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Default     string   `json:"default,omitempty"`
	Description string   `json:"description"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
}

func num(v float64) *float64 { return &v }

var questionTypes = []string{"single", "multi", "exact", "regex", "order", "match", "terminal", "text", "upload", "signoff"}

// Fields describes every YAML key of the content types, keyed "<Go type>.<key>". TestEveryContentFieldIsDescribed
// fails when a content field has no entry here.
var Fields = map[string]Field{
	"Training.id":              {Required: true, Description: "The training's id: its key in the platform's trainings.yaml. Edits can't change it; progress is stored under it."},
	"Training.title":           {Required: true, Description: "Shown on the Hearth, in the catalog and on every page of the training."},
	"Training.description":     {Description: "One or two sentences for the catalog."},
	"Training.maintainers":     {Description: "Emails of the people who review content edits to this training. Change it in git only."},
	"Training.progression":     {Enum: []string{"linear", "free"}, Default: "linear", Description: "linear: modules unlock in order. free: any module can be opened at any time."},
	"Training.estimated_hours": {Min: num(0), Description: "Rough hours to finish, shown in the catalog."},
	"Training.modules":         {Required: true, Description: "Module folder names under modules/, in the order trainees take them."},

	"Module.title":      {Required: true, Description: "Shown in the training outline."},
	"Module.completion": {Enum: []string{"all_items", "score"}, Default: "all_items", Description: "all_items: every item must be done. score: the module completes when the trainee's share of points reaches threshold."},
	"Module.threshold":  {Min: num(0), Max: num(1), Description: "Only with completion: score. The share of points needed, above 0 and at most 1 (0.7 = 70%)."},
	"Module.items":      {Required: true, Description: "The module's readings, quiz and lab, in order. Each entry is one of reading: <file>, quiz: quiz.yaml or lab: <folder>."},

	"Quiz.pass_threshold": {Min: num(0), Max: num(1), Default: "0.8", Description: "Share of points needed to pass (default 0.8)."},
	"Quiz.max_attempts":   {Min: num(0), Description: "Attempts allowed; 0 or unset means unlimited."},
	"Quiz.cooldown":       {Description: "Wait between attempts, e.g. 10m. Unset means none."},
	"Quiz.questions":      {Description: "The questions. Terminal questions are answered inside the module's lab."},

	"Question.id":             {Required: true, Description: "Unique within the quiz. Lab tasks name terminal questions by it."},
	"Question.type":           {Required: true, Enum: questionTypes, Description: "single, multi, exact, regex, order and match are scored at once; terminal is checked by a script in the lab; text, upload and signoff are scored by a person on the Anvil."},
	"Question.prompt":         {Required: true, Description: "The question, in Markdown."},
	"Question.options":        {Description: "single and multi: the choices. order: the items in their correct order (trainees see them shuffled)."},
	"Question.pairs":          {Description: "match: [left, right] pairs in their correct matching."},
	"Question.answer":         {Description: "single: the index of the right option (0 is the first). multi: a list of indexes. exact: the expected text. regex: a pattern the whole answer must match."},
	"Question.case_sensitive": {Description: "exact and regex: compare letter case too (default: ignore it)."},
	"Question.points":         {Min: num(0), Default: "1", Description: "Points the question is worth (default 1)."},
	"Question.check":          {Description: "terminal: the check script, relative to the module's lab folder."},
	"Question.run_in":         {Description: "terminal: the service the check runs in; defaults to the first terminal's service."},
	"Question.rubric":         {Description: "text and upload: what the scorer looks for. Never shown to trainees."},

	"Lab.id":           {Required: true, Description: "The lab's id."},
	"Lab.runtime":      {Required: true, Enum: []string{"local", "cluster", "terraform", "aws"}, Description: "local: Docker on the trainee's laptop. cluster: Helm charts installed on a Kubernetes cluster the trainee picks, through their laptop agent. terraform: a Terraform module applied to a cloud (set cloud), after cost approval. aws: the same as terraform with cloud: aws."},
	"Lab.ttl":          {Description: "How long the lab may run, e.g. 1h; unset uses the program's default."},
	"Lab.idle_timeout": {Description: "Stop the lab after this long without terminal activity."},
	"Lab.idle_warning": {Default: "5m", Description: "Warn the trainee this long before the idle stop (default 5m); shorter than idle_timeout."},
	"Lab.task_order":   {Enum: []string{"linear", "free"}, Default: "linear", Description: "linear: tasks unlock in order. free: any order."},
	"Lab.hint_cost":    {Min: num(0), Description: "Points a hint costs unless the hint sets its own cost."},
	"Lab.compose":      {Default: "compose.yaml", Description: "local labs: the Docker Compose file, relative to the lab folder."},
	"Lab.terminals":    {Required: true, Description: "The terminals the trainee gets, each attached to a service."},
	"Lab.setup":        {Description: "A script run once when the lab starts."},
	"Lab.tasks":        {Required: true, Description: "The lab's tasks."},
	"Lab.cloud":        {Enum: []string{"aws"}, Description: "runtime: terraform only: the cloud the lab runs on. Only aws today."},
	"Lab.aws":          {Description: "runtime: terraform (cloud: aws) or runtime: aws only: the region, the hourly cost ceiling, and prices and usage for what Crucible can't price itself."},
	"Lab.cluster":      {Description: "runtime: cluster only: the Helm charts installed, in order, into the lab's namespace."},

	"ClusterLab.charts":       {Required: true, Description: "The charts to install, in order. Each becomes a Helm release in the lab's namespace."},
	"ClusterLab.cluster_wide": {Description: "Allow the charts to create cluster-wide resources (CRDs, ClusterRoles, Namespaces and the like). Default: refused."},
	"ClusterLab.resources":    {Description: "On Crucible's cluster only: how much room the lab gets (cpu, memory, cpu_limit, memory_limit, storage, pods). Anything left out takes the default for the lab's isolation."},
	"ClusterLab.isolation":    {Enum: []string{"vcluster", "namespace"}, Default: "vcluster", Description: "vcluster: each hosted lab gets a virtual cluster. namespace: the charts install straight into the lab's namespace on Crucible's cluster, with smaller defaults; no cluster-wide resources."},
	"ClusterLab.web":          {Description: "Up to 3 services of the lab to open in the browser (on Crucible's cluster only): name, service and port."},

	"LabWeb.name":    {Required: true, Description: "The link's name: a lowercase DNS label of at most 15 characters, unique in the lab."},
	"LabWeb.service": {Required: true, Description: "The Kubernetes Service in the lab's namespace to open; at most 39 characters in a vCluster lab."},
	"LabWeb.port":    {Required: true, Min: num(1), Description: "The Service's port, 1 to 65535."},

	"ClusterChart.name":    {Required: true, Description: "The release name: lowercase letters, digits and dashes, at most 53 characters. Ready checks name it."},
	"ClusterChart.path":    {Required: true, Description: "The chart folder, relative to the lab folder; it needs a Chart.yaml."},
	"ClusterChart.values":  {Description: "A values file, relative to the lab folder."},
	"ClusterChart.timeout": {Default: "5m", Description: "How long to wait for the release to be ready (default 5m)."},

	"AWSConfig.region":         {Required: true, Description: "AWS region for the lab's resources, e.g. eu-west-1."},
	"AWSConfig.max_hourly_usd": {Required: true, Min: num(0), Description: "The most the lab's resources may cost per hour, in US dollars; above 0."},
	"AWSConfig.prices":         {Description: "Resource type → USD per hour, for resource types Crucible can't price from AWS list prices. A type that is neither priced nor declared here is refused."},
	"AWSConfig.usage":          {Description: "Resource address → usage attribute → monthly amount (e.g. aws_s3_bucket.data: {storage_gb: 10}), for usage-priced resources. Amounts are 0 or more."},
	"AWSConfig.direct_ssh":     {Description: "Lets the workspace reach TCP 22 on machines in the lab subnets, never the Crucible node. Needs the install's lab network in the lab's region, or the lab refuses to start."},

	"Terminal.name":    {Required: true, Description: "The terminal tab's label; unique within the lab."},
	"Terminal.service": {Description: "The compose service (workspace for aws labs) the terminal opens in. Cluster labs: leave it out; terminals open in the toolbox."},
	"Terminal.size":    {Description: "A fixed size, COLSxROWS (40-250 x 10-100), e.g. 80x24 for a serial console (GRUB draws on 80x24). Left out: the terminal fits its panel."},

	"Script.script":  {Description: "The script's path, relative to the lab folder. It must be executable. Required, except for a cluster lab's ready check."},
	"Script.run_in":  {Description: "The service the script runs in. Required, except in cluster labs, where scripts run in the toolbox."},
	"Script.ready":   {Description: "Cluster labs, checks only, instead of script: release names that must be ready, or [all]."},
	"Script.timeout": {Description: "Longest run time (default 30s for checks, 60s for setup)."},

	"Task.id":           {Required: true, Description: "Unique within the lab."},
	"Task.instructions": {Required: true, Description: "Markdown file with the task's instructions, relative to the lab folder."},
	"Task.check":        {Description: "A script that exits 0 when the task is done."},
	"Task.setup":        {Description: "A script run when the task starts, e.g. to break something on purpose."},
	"Task.quiz":         {Description: "The id of a terminal question in the module's quiz.yaml that scores this task."},
	"Task.points":       {Min: num(0), Default: "1", Description: "Points the task is worth (default 1, or the question's points with quiz)."},
	"Task.human_review": {Description: "A person scores the task on the Anvil instead of a check."},
	"Task.rubric":       {Description: "human_review only: what the scorer looks for. Never shown to trainees."},
	"Task.hints":        {Description: "Hints the trainee can reveal, each costing points."},

	"Hint.text": {Description: "The hint, in Markdown. Use either text or file."},
	"Hint.file": {Description: "A Markdown file with the hint, relative to the lab folder."},
	"Hint.cost": {Min: num(0), Description: "Points this hint costs; defaults to the lab's hint_cost. At most the task's points."},
}

func init() {
	for k, f := range Fields {
		f.Name = k[strings.LastIndex(k, ".")+1:]
		Fields[k] = f
	}
}
