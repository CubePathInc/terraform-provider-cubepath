# Email goes to the account that creates the channel
resource "cubepath_alert_channel" "email" {
  name = "ops-email"
  type = "email"
}

resource "cubepath_alert_channel" "slack" {
  name        = "ops-slack"
  type        = "slack"
  webhook_url = var.slack_webhook_url
}

# On-call: PagerDuty Events API v2. region and severity are optional.
resource "cubepath_alert_channel" "pagerduty" {
  name        = "oncall-pagerduty"
  type        = "pagerduty"
  routing_key = var.pagerduty_routing_key
  region      = "eu"
  severity    = "critical"
}

resource "cubepath_alert_channel" "squadcast" {
  name        = "oncall-squadcast"
  type        = "squadcast"
  webhook_url = var.squadcast_webhook_url
}

resource "cubepath_alert_channel" "betterstack" {
  name        = "oncall-betterstack"
  type        = "betterstack"
  webhook_url = var.betterstack_webhook_url
}

# Signed webhook (Standard Webhooks). The API creates the signing secret and shows it once.
resource "cubepath_alert_channel" "webhook" {
  name        = "incident-tool"
  type        = "signed_webhook"
  webhook_url = "https://alerts.example.com/cubepath"
  auth_token  = var.webhook_bearer_token # optional, sent as a Bearer token
  lang        = "en"
}

output "webhook_signing_secret" {
  value     = cubepath_alert_channel.webhook.signing_secret
  sensitive = true
}

resource "cubepath_alert_channel" "teams" {
  name        = "ops-teams"
  type        = "teams"
  webhook_url = var.teams_webhook_url
  lang        = "es"
}

resource "cubepath_alert_channel" "telegram" {
  name      = "ops-telegram"
  type      = "telegram"
  bot_token = var.telegram_bot_token
  chat_id   = "-1001234567890"
}
