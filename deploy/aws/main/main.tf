locals {
  public     = var.access == "public"
  public_url = var.public_url != "" ? var.public_url : "https://${var.domain}"
  host       = local.public ? var.domain : "" # empty: the Ingress matches any Host (through the tunnel it's localhost:<port>)
  lab_web    = var.lab_web == null ? !local.public : var.lab_web
}

data "aws_vpc" "default" {
  count   = var.subnet_id == "" ? 1 : 0
  default = true
}

data "aws_subnets" "default" {
  count = var.subnet_id == "" ? 1 : 0
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.default[0].id]
  }
  filter {
    name   = "default-for-az"
    values = ["true"]
  }
}

data "aws_subnet" "given" {
  count = var.subnet_id == "" ? 0 : 1
  id    = var.subnet_id
}

locals {
  vpc_id    = var.subnet_id == "" ? data.aws_vpc.default[0].id : data.aws_subnet.given[0].vpc_id
  subnet_id = var.subnet_id == "" ? sort(data.aws_subnets.default[0].ids)[0] : var.subnet_id
}

data "aws_ssm_parameter" "ubuntu" {
  name = "/aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id"
}

locals {
  # access = ssm opens nothing: people arrive through a Session Manager port-forward, which needs no inbound rule.
  web_ingress = { for port, what in { "80" = "HTTP (ACME challenge + redirect)", "443" = "HTTPS" } : port => what if local.public }
}

resource "aws_security_group" "web" {
  name   = "${var.name}-web"
  vpc_id = local.vpc_id
  dynamic "ingress" {
    for_each = local.web_ingress
    content {
      description      = ingress.value
      from_port        = ingress.key
      to_port          = ingress.key
      protocol         = "tcp"
      cidr_blocks      = ["0.0.0.0/0"]
      ipv6_cidr_blocks = ["::/0"]
    }
  }
  egress {
    from_port        = 0
    to_port          = 0
    protocol         = "-1"
    cidr_blocks      = ["0.0.0.0/0"]
    ipv6_cidr_blocks = ["::/0"]
  }
}

# --- secrets (SecureString, read by deploy.sh through the instance role) ---
data "aws_cognito_user_pool_client" "crucible" {
  user_pool_id = var.cognito_user_pool_id
  client_id    = var.oidc_client_id
}

resource "random_password" "db" {
  length  = 32
  special = false # used inside a postgres:// URL
}

resource "random_password" "quiz" {
  length  = 48
  special = false
}

resource "random_password" "hook" {
  length  = 32
  special = false
}

locals {
  params = {
    oidc_client_secret = data.aws_cognito_user_pool_client.crucible.client_secret
    git_credentials    = var.git_credentials == "" ? "none" : var.git_credentials # SSM rejects empty values
    git_hook_secret    = random_password.hook.result
    db_password        = random_password.db.result
    quiz_secret        = random_password.quiz.result
    ghcr_pull_token    = var.ghcr_pull_token
  }
}

# Non-secret node settings. deploy.sh re-reads this on every run, so tfvars changes reach a running node.
resource "aws_ssm_parameter" "env" {
  name  = "/${var.name}/env"
  type  = "String"
  value = <<-ENV
    REGION=${var.region}
    NAME=${var.name}
    DATA_BUCKET=${var.data_bucket}
    DOMAIN=${var.domain}
    ACCESS=${var.access}
    PUBLIC_URL=${local.public_url}
    HOST=${local.host}
    TLS_ENABLED=${local.public}
    OIDC_ISSUER=${var.oidc_issuer}
    OIDC_CLIENT_ID=${var.oidc_client_id}
    BACKUP_CRON='${var.backup_cron}'
    TIMEZONE=${var.schedule_timezone}
    GIT_BOT_NAME='${var.git_bot_name}'
    GIT_BOT_EMAIL=${var.git_bot_email}
    BOOTSTRAP_ADMIN='${var.bootstrap_admin}'
    SMTP_ADDR='${var.smtp_addr}'
    SMTP_FROM='${var.smtp_from}'
    SMTP_USERNAME='${var.smtp_username}'
    SMTP_PASSWORD_SET='${nonsensitive(var.smtp_password != "") ? "1" : ""}'
  ENV
}

# Helm values deploy.sh passes with -f. Changing them needs only `crucible aws up`, no node rebuild.
resource "aws_ssm_parameter" "helm_values" {
  name = "/${var.name}/helm-values"
  type = "String"
  # toolboxImage and workspaceImage only when set: deploy.sh applies these after the release's chart values, so an
  # empty value here would replace the release's pinned image.
  value = yamlencode(merge({
    awsLabs = merge({
      enabled     = var.lab_role_arn != ""
      labRoleArn  = var.lab_role_arn
      opsRoleArn  = var.lab_ops_role_arn
      stateBucket = var.lab_state_bucket
      stateRegion = var.lab_state_region
      regions     = var.lab_regions == "" ? var.region : var.lab_regions
      # estimates (plan role) and billed spend (the billing export)
      planRoleArn  = var.lab_plan_role_arn
      exportBucket = var.lab_export_bucket
      exportPrefix = var.lab_export_prefix
      exportName   = var.lab_export_name
      # where the account's monthly bill is read for the account limit
      spendSource = var.lab_spend_source
      budgetName  = var.lab_budget_name
      # where lab modules launch (var.crucible_vpc_id, var.crucible_subnet_ids); empty: the default VPC
      vpcId     = var.lab_vpc_id
      subnetIds = var.lab_subnet_ids
      # OS-level labs: the instance profile modules may attach, and the CIDRs direct_ssh labs open TCP 22 to
      instanceProfile = var.lab_instance_profile
      subnetCidrs     = var.lab_subnet_cidrs
    }, var.workspace_image == "" ? {} : { workspaceImage = var.workspace_image })
    labs              = { sleepSchedule = var.schedule_enabled ? var.labs_sleep_cron : "" }
    hostedClusterLabs = { enabled = var.hosted_cluster_labs, maxLabs = var.hosted_cluster_max_labs, maxNamespaceLabs = var.hosted_cluster_max_namespace_labs, maxLab = var.hosted_cluster_max_lab }
    labWeb            = { domain = local.lab_web ? var.lab_web_domain : "" } # "": off
  }, var.toolbox_image == "" ? {} : { toolboxImage = var.toolbox_image }))
}

resource "aws_ssm_parameter" "secret" {
  for_each = toset(["oidc_client_secret", "git_credentials", "git_hook_secret", "db_password", "quiz_secret", "ghcr_pull_token"])
  name     = "/${var.name}/${each.key}"
  type     = "SecureString"
  value    = local.params[each.key]
}

# Only when set: SSM rejects empty values, and deploy.sh reads it only when /<name>/env says SMTP_PASSWORD_SET.
resource "aws_ssm_parameter" "smtp_password" {
  count = nonsensitive(var.smtp_password != "") ? 1 : 0
  name  = "/${var.name}/smtp_password"
  type  = "SecureString"
  value = var.smtp_password
}

# --- instance role ---
data "aws_iam_policy_document" "ec2_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

data "aws_iam_policy_document" "node" {
  statement {
    actions   = ["s3:ListBucket"]
    resources = ["arn:aws:s3:::${var.data_bucket}"]
  }
  statement {
    actions   = ["s3:GetObject"]
    resources = ["arn:aws:s3:::${var.data_bucket}/*"]
  }
  statement {
    actions   = ["s3:PutObject"]
    resources = ["arn:aws:s3:::${var.data_bucket}/snapshots/*", "arn:aws:s3:::${var.data_bucket}/latest/crucible-latest.dump", "arn:aws:s3:::${var.data_bucket}/uploads/*"]
  }
  statement {
    actions   = ["ssm:GetParameter", "ssm:GetParameters"]
    resources = ["arn:aws:ssm:${var.region}:*:parameter/${var.name}/*"]
  }
  dynamic "statement" {
    for_each = var.lab_role_arn == "" ? [] : [1]
    content {
      actions   = ["sts:AssumeRole", "sts:TagSession"] # lab sessions carry crucible:* tags
      resources = [var.lab_role_arn, var.lab_ops_role_arn]
    }
  }
  dynamic "statement" {
    for_each = var.lab_plan_role_arn == "" ? [] : [1]
    content {
      actions   = ["sts:AssumeRole"] # estimates' read-only terraform plan; no session tags
      resources = [var.lab_plan_role_arn]
    }
  }
}

resource "aws_iam_role" "node" {
  name               = "${var.name}-node"
  assume_role_policy = data.aws_iam_policy_document.ec2_assume.json
}

resource "aws_iam_role_policy_attachment" "ssm_core" {
  role       = aws_iam_role.node.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_role_policy" "node" {
  role   = aws_iam_role.node.id
  policy = data.aws_iam_policy_document.node.json
}

resource "aws_iam_instance_profile" "node" {
  name = "${var.name}-node"
  role = aws_iam_role.node.name
}

# --- the node ---
resource "aws_instance" "node" {
  ami                         = data.aws_ssm_parameter.ubuntu.insecure_value
  instance_type               = var.instance_type
  subnet_id                   = local.subnet_id
  associate_public_ip_address = local.public ? null : false
  vpc_security_group_ids      = [aws_security_group.web.id]
  iam_instance_profile        = aws_iam_instance_profile.node.name

  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1 # no pod on the pod network gets a token; the API and backup/restore pods use hostNetwork
  }

  root_block_device {
    volume_type = "gp3"
    volume_size = var.disk_gb
    encrypted   = true
  }

  user_data = templatefile("${path.module}/bootstrap.sh.tftpl", {
    region      = var.region
    name        = var.name
    acme_email  = var.acme_email
    access      = var.access
    lab_web     = local.lab_web
    k3s_version = var.k3s_version
    timezone    = var.schedule_timezone

    sysbox_version      = var.sysbox_version
    sysbox_sha256_amd64 = var.sysbox_sha256_amd64
  })

  tags = { Name = var.name, "crucible:public-url" = local.public_url } # `crucible aws connect` finds the node and its port by these

  depends_on = [aws_ssm_parameter.env, aws_ssm_parameter.secret, aws_ssm_parameter.smtp_password, aws_ssm_parameter.helm_values, aws_iam_role_policy.node]

  lifecycle {
    ignore_changes = [ami, user_data] # never replace the node because Ubuntu published a new AMI
  }
}

resource "aws_eip" "web" {
  count    = local.public ? 1 : 0
  instance = aws_instance.node.id
  domain   = "vpc"
}

# The Elastic IP became counted: keep existing public installs' address instead of replacing it.
moved {
  from = aws_eip.web
  to   = aws_eip.web[0]
}

resource "aws_route53_record" "web" {
  count   = local.public && var.route53_zone_id != "" ? 1 : 0
  zone_id = var.route53_zone_id
  name    = var.domain
  type    = "A"
  ttl     = 300
  records = [aws_eip.web[0].public_ip]
}
