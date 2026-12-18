# Example: Cloud Alerts on a VPS, sent to email, Slack and PagerDuty

terraform {
  required_providers {
    cubepath = {
      source  = "cubepathinc/cubepath"
      version = "~> 0.8"
    }
  }
}

provider "cubepath" {}

variable "project_id" {
  type = number
}

variable "vps_id" {
  type = string
}

variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

# Email channels send to the email of the account that creates them
resource "cubepath_alert_channel" "email" {
  name = "ops-email"
  type = "email"
}

resource "cubepath_alert_channel" "slack" {
  name        = "ops-slack"
  type        = "slack"
  webhook_url = var.slack_webhook_url
}

# On-call channels (PagerDuty, Squadcast, Better Stack), a signed webhook, Teams and Telegram
# are created the same way: see the cubepath_alert_channel resource page.
variable "pagerduty_routing_key" {
  type      = string
  sensitive = true
}

resource "cubepath_alert_channel" "pagerduty" {
  name        = "oncall-pagerduty"
  type        = "pagerduty"
  routing_key = var.pagerduty_routing_key
  severity    = "critical"
}

resource "cubepath_alert_rule" "cpu" {
  project_id       = var.project_id
  name             = "web cpu high"
  target_type      = "vps"
  target_id        = var.vps_id
  metric_type      = "cpu"
  operator         = "gt"
  threshold        = 85
  duration_seconds = 300
  channel_ids      = [cubepath_alert_channel.email.id, cubepath_alert_channel.slack.id, cubepath_alert_channel.pagerduty.id]
}

resource "cubepath_alert_rule" "disk" {
  project_id  = var.project_id
  name        = "web disk almost full"
  target_type = "vps"
  target_id   = var.vps_id
  metric_type = "disk"
  operator    = "gte"
  threshold   = 90
  channel_ids = [cubepath_alert_channel.email.id]
}

# A state signal has a fixed condition: leave out operator and threshold
variable "cluster_id" {
  type = string
}

resource "cubepath_alert_rule" "node_memory" {
  project_id  = var.project_id
  name        = "cluster node memory pressure"
  target_type = "kubernetes_cluster"
  target_id   = var.cluster_id
  metric_type = "node_memory_pressure"
  channel_ids = [cubepath_alert_channel.email.id]
}
