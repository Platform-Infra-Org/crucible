variable "region" { type = string }
variable "data_bucket" { type = string }
variable "name" {
  type    = string
  default = "crucible"
}
variable "domain" {
  type        = string
  default     = ""
  description = "access = public: the public hostname, e.g. crucible.example.com (point an A record at the public_ip output, or set route53_zone_id)"
  validation {
    condition     = var.access != "public" || var.domain != ""
    error_message = "access = public needs domain"
  }
}
variable "route53_zone_id" {
  type    = string
  default = ""
}
variable "acme_email" {
  type        = string
  default     = ""
  description = "access = public: the Let's Encrypt account email"
  validation {
    condition     = var.access != "public" || var.acme_email != ""
    error_message = "access = public needs acme_email (Let's Encrypt)"
  }
}
variable "access" {
  type        = string
  default     = "public"
  description = "Set by `crucible aws up` from the persistent stack: public or ssm"
  validation {
    condition     = contains(["public", "ssm"], var.access)
    error_message = "access must be public or ssm"
  }
}
variable "public_url" {
  type        = string
  default     = ""
  description = "Set by `crucible aws up` from the persistent stack. Empty (a persistent stack made before access existed): https://<domain>"
  validation {
    condition     = var.public_url == "" || can(regex("^https?://[^/]+$", var.public_url))
    error_message = "public_url must be http(s)://host[:port] with no path"
  }
}
variable "subnet_id" {
  type        = string
  default     = ""
  description = "The subnet the node runs in. Required for access = ssm (an existing workload subnet): set by `crucible aws up` from the persistent stack (init --subnet-id), which wins over crucible.tfvars. Empty in public mode: the default VPC's first default subnet"
  validation {
    condition     = (var.access != "ssm" || var.subnet_id != "") && (var.subnet_id == "" || can(regex("^subnet-[0-9a-f]+$", var.subnet_id)))
    error_message = "access = ssm needs subnet_id (subnet-<hex>), an existing subnet the node can reach the internet from"
  }
}
variable "instance_type" {
  type    = string
  default = "t3a.xlarge"
}
variable "disk_gb" {
  type    = number
  default = 100
}
# renovate: datasource=github-releases depName=k3s-io/k3s
variable "k3s_version" {
  type    = string
  default = "v1.34.1+k3s1"
}
# renovate: datasource=github-releases depName=nestybox/sysbox
variable "sysbox_version" {
  type        = string
  default     = "0.7.1"
  description = "Sysbox CE release for AWS lab workspace pods (needs containerd >= 2.0.5, i.e. k3s >= 1.32; 0.7.1 fixes sysfs mounts on Ubuntu 24.04 + containerd 2.x)"
}
variable "sysbox_sha256_amd64" {
  type        = string
  default     = "9d6d5484f980d0a17f86c492c1262015c2afb66280bdb97215b79fde6a0261c5"
  description = "sha256 of sysbox-ce_<sysbox_version>.linux_amd64.deb (GitHub release digest); update together with sysbox_version. amd64 only: the node is x86_64 (t3a)"
}
variable "schedule_enabled" {
  type    = bool
  default = true
}
variable "schedule_timezone" {
  type    = string
  default = "Europe/Bucharest"
}
variable "wake_cron" {
  type    = string
  default = "cron(30 7 ? * MON-FRI *)"
}
variable "sleep_cron" {
  type    = string
  default = "cron(30 19 ? * MON-FRI *)"
}
variable "backup_cron" {
  type        = string
  default     = "15 19 * * *"
  description = "Kubernetes cron (node timezone = schedule_timezone); keep it before sleep_cron"
}
variable "labs_sleep_cron" {
  type        = string
  default     = "0 19 * * 1-5"
  description = "Kubernetes cron (node timezone = schedule_timezone): AWS labs go to sleep (crucible labs bedtime), Mon-Fri like sleep_cron (1-5: 0 is Sunday); keep it 30 minutes before sleep_cron and before backup_cron. Applies only with schedule_enabled"
  validation {
    condition     = can(regex("^\\S+ \\S+ \\S+ \\S+ \\S+$", var.labs_sleep_cron))
    error_message = "labs_sleep_cron is a 5-field Kubernetes cron, e.g. \"0 19 * * 1-5\""
  }
}
variable "git_credentials" {
  type        = string
  default     = ""
  sensitive   = true
  description = "Lines for git's credential store, e.g. https://bot:TOKEN@git.example.com. The token needs push (write) access to the training repos: the bot merges reviewed content edits."
}
variable "git_bot_name" {
  type    = string
  default = "Crucible Bot"
}
variable "git_bot_email" {
  type        = string
  default     = "crucible-bot@example.com"
  description = "Author email of the config commits the UI pushes. Use one your git host accepts (e.g. the bot account's verified email)."
}
# Set by `crucible aws up` from the persistent stack's Cognito outputs.
variable "oidc_issuer" { type = string }
variable "oidc_client_id" { type = string }
variable "cognito_user_pool_id" { type = string }

# Set by `crucible aws up` from the deploy/aws/labs outputs; empty = aws labs off.
variable "lab_role_arn" {
  type    = string
  default = ""
  validation {
    condition     = var.lab_role_arn == "" || (var.lab_plan_role_arn != "" && (var.lab_export_bucket == "") == (var.lab_export_name == ""))
    error_message = "aws labs need the plan role (lab_plan_role_arn), and an export bucket goes with its name (lab_export_bucket, lab_export_name): re-run `crucible aws labs-init`, then `crucible aws up`."
  }
}
variable "lab_ops_role_arn" {
  type    = string
  default = ""
}
variable "lab_state_bucket" {
  type    = string
  default = ""
}
variable "lab_state_region" {
  type    = string
  default = ""
}
variable "lab_regions" {
  type        = string
  default     = ""
  description = "Comma-separated regions aws labs may use (the labs stack's allowed_regions)"
}
variable "lab_plan_role_arn" {
  type        = string
  default     = ""
  description = "The read-only role cost estimates plan with"
}
variable "lab_export_bucket" {
  type        = string
  default     = ""
  description = "The billing export (CUR 2.0) bucket billed spend is read from; empty: billed spend is off (labs-init --billing-export=false)"
}
variable "lab_export_prefix" {
  type    = string
  default = "cur"
}
variable "lab_export_name" {
  type    = string
  default = ""
}
variable "lab_spend_source" {
  type        = string
  default     = ""
  description = "Set by up from the labs stack: budget or cost_explorer; empty: the account's bill is not read"
}
variable "lab_budget_name" {
  type    = string
  default = ""
}
variable "lab_vpc_id" {
  type        = string
  default     = ""
  description = "Set by `crucible aws up` from the labs stack: the VPC lab modules launch into (empty: the default VPC)"
}
variable "lab_subnet_ids" {
  type        = string
  default     = ""
  description = "Set by `crucible aws up` from the labs stack: comma-separated subnets lab modules launch into"
}
variable "lab_instance_profile" {
  type        = string
  default     = ""
  description = "Set by `crucible aws up` from the labs stack: the instance profile lab modules may attach (var.crucible_instance_profile)"
}
variable "lab_subnet_cidrs" {
  type        = string
  default     = ""
  description = "Set by `crucible aws up` from the labs stack: comma-separated CIDRs of the lab subnets (direct_ssh labs)"
}
variable "workspace_image" {
  type        = string
  default     = ""
  description = "The AWS lab workspace image by digest (deploy/workspace). Empty = the release's pinned image (chart values); set = an override."
  validation {
    condition     = var.workspace_image == "" || can(regex("^[A-Za-z0-9][A-Za-z0-9._/:-]*@sha256:[0-9a-f]{64}$", var.workspace_image))
    error_message = "workspace_image must be empty or pinned by digest: <image>@sha256:<64 hex>"
  }
}
variable "bootstrap_admin" {
  type        = string
  default     = ""
  description = "Email of the first admin, seeded once into an empty admins table; they configure everything else in the UI. Invite the same email in Cognito first."
  validation {
    condition     = var.bootstrap_admin == "" || can(regex("^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+$", var.bootstrap_admin))
    error_message = "bootstrap_admin must be empty or a plain email address (letters, digits and . _ % + - only)."
  }
}
variable "toolbox_image" {
  type        = string
  default     = ""
  description = "Cluster labs: the toolbox image trainees' laptops pull (deploy/toolbox), pinned by digest (<image>@sha256:<64 hex>). Empty = the release's pinned image (chart values); set = an override."
  validation {
    condition     = var.toolbox_image == "" || can(regex("^[A-Za-z0-9][A-Za-z0-9._/:-]*@sha256:[0-9a-f]{64}$", var.toolbox_image))
    error_message = "toolbox_image must be empty or an image pinned by digest, e.g. ghcr.io/you/crucible-toolbox@sha256:<64 hex>: laptops pull it, so never a tag."
  }
}

variable "hosted_cluster_labs" {
  type        = bool
  default     = false
  description = "Cluster labs on Crucible's own cluster: a vCluster per lab on the node, for trainees without a laptop agent. Needs the toolbox image (the release's, or toolbox_image) and the node's firewall to allow the hosts in docs/runbooks/aws.md."
}

variable "lab_web" {
  type        = bool
  default     = null
  description = "Hosted labs' web UIs (lab.yaml cluster.web), each at <name>-<id>.<lab_web_domain> through Traefik's Gateway provider. Empty: on with access = ssm (the one tunnel carries them), off with public, which has no wildcard DNS or certificate for them. Takes hosted_cluster_labs to show anything. The node's Traefik setting is written at first boot: a node built without it needs a rebuild."
  validation {
    condition     = var.lab_web != true || var.access == "ssm"
    error_message = "lab_web needs access = ssm: a public install has no wildcard DNS or certificate for lab hostnames"
  }
}

variable "lab_web_domain" {
  type        = string
  default     = "lab.localhost"
  description = "The parent domain of lab web UIs. Browsers send *.localhost to the loopback address, so through `crucible aws connect` a UI is http://<name>-<id>.lab.localhost:<port>/."
  validation {
    condition     = can(regex("^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*(:[0-9]+)?$", var.lab_web_domain))
    error_message = "lab_web_domain is a lower-case domain name, optionally with :port, such as lab.localhost"
  }
}

variable "hosted_cluster_max_labs" {
  type        = number
  default     = 3
  description = "At most this many hosted cluster labs run at once; a start past it is refused. Each lab requests 750m CPU and 2 GiB by default, so the default t3a.xlarge (4 vCPU) fits 3 beside Crucible."
  validation {
    condition     = var.hosted_cluster_max_labs >= 1 && floor(var.hosted_cluster_max_labs) == var.hosted_cluster_max_labs
    error_message = "hosted_cluster_max_labs must be a positive whole number."
  }
}

variable "hosted_cluster_max_namespace_labs" {
  type        = number
  default     = 8
  description = "At most this many hosted cluster labs with isolation: namespace run at once, counted apart from the vCluster ones. Each requests 250m CPU and 512 MiB by default and runs no API server of its own."
  validation {
    condition     = var.hosted_cluster_max_namespace_labs >= 1 && floor(var.hosted_cluster_max_namespace_labs) == var.hosted_cluster_max_namespace_labs
    error_message = "hosted_cluster_max_namespace_labs must be a positive whole number."
  }
}

variable "hosted_cluster_max_lab" {
  type        = map(string)
  default     = { cpu = "4", memory = "8Gi", cpu_limit = "16", memory_limit = "16Gi", pods = "100", storage = "50Gi" }
  description = "The most one hosted cluster lab may ask for (lab.yaml cluster.resources); a lab over any value is refused. Keys: cpu, memory, cpu_limit, memory_limit, pods, storage; any left out keep the chart's default."
  validation {
    condition     = alltrue([for k in keys(var.hosted_cluster_max_lab) : contains(["cpu", "memory", "cpu_limit", "memory_limit", "pods", "storage"], k)])
    error_message = "hosted_cluster_max_lab keys are cpu, memory, cpu_limit, memory_limit, pods and storage."
  }
  validation {
    condition = alltrue([for k, v in var.hosted_cluster_max_lab : k == "pods" ? can(regex("^[1-9][0-9]*$", v)) : (
    can(regex("^([0-9]+(\\.[0-9]*)?|\\.[0-9]+)(m|k|M|G|T|P|E|Ki|Mi|Gi|Ti|Pi|Ei)?$", v)) && can(regex("[1-9]", v)))])
    error_message = "hosted_cluster_max_lab values are positive Kubernetes quantities, such as \"4\", \"1500m\" or \"8Gi\"; pods a positive whole number."
  }
}

# Email (optional). Without smtp_addr Crucible sends no email; Slack/Teams webhooks still work.
variable "smtp_addr" {
  type        = string
  default     = ""
  description = "SMTP server as host:port, e.g. email-smtp.eu-west-1.amazonaws.com:587. Empty = no email (keys added to crucible-secrets by hand are kept)."
  validation {
    condition     = var.smtp_addr == "" || can(regex("^[A-Za-z0-9.-]+:[0-9]{1,5}$", var.smtp_addr))
    error_message = "smtp_addr must be empty or host:port, e.g. smtp.example.com:587."
  }
}
variable "smtp_from" {
  type        = string
  default     = ""
  description = "Sender: an address or \"Name <address>\" (default in the API: crucible@localhost)"
  validation {
    condition     = !can(regex("['\\x00-\\x1f]", var.smtp_from))
    error_message = "smtp_from must not contain a single quote or a control character."
  }
}
variable "smtp_username" {
  type    = string
  default = ""
  validation {
    condition     = !can(regex("['\\x00-\\x1f]", var.smtp_username))
    error_message = "smtp_username must not contain a single quote or a control character."
  }
}
variable "smtp_password" {
  type        = string
  default     = ""
  sensitive   = true
  description = "Stored as the SecureString /<name>/smtp_password; deploy.sh copies it into crucible-secrets"
}

variable "ghcr_pull_token" {
  type        = string
  sensitive   = true
  description = "A classic GitHub personal access token with read:packages only (GHCR does not take fine-grained tokens): the node pulls Crucible's private chart and server image from GHCR"
  validation {
    condition     = var.ghcr_pull_token != ""
    error_message = "ghcr_pull_token is required (a classic GitHub personal access token with read:packages)"
  }
  validation {
    condition     = can(regex("^[A-Za-z0-9_]+$", var.ghcr_pull_token))
    error_message = "ghcr_pull_token must be a GitHub token: letters, digits and _ only"
  }
}
