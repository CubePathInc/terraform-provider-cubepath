# Spot instances: cheaper servers that CubePath can interrupt. An interrupted spot VPS is deleted after a notice,
# so keep nothing you cannot lose on it. The next terraform apply creates it again.

terraform {
  required_providers {
    cubepath = {
      source = "cubepathinc/cubepath"
    }
  }
}

variable "project_id" {
  type = number
}

variable "ssh_key_id" {
  type = number
}

variable "webhook_url" {
  type = string
}

# Spot plans end in ".spot"; the spot attribute tells them apart.
data "cubepath_vps_plans" "miami" {
  location = "us-mia-1"
}

output "spot_plans" {
  value = [for p in data.cubepath_vps_plans.miami.plans : p.plan_name if p.spot]
}

resource "cubepath_vps" "worker" {
  name          = "worker-1"
  project_id    = var.project_id
  location      = "us-mia-1"
  plan_name     = "gp.small.spot"
  template_name = "debian-12"
  ssh_key_ids   = [var.ssh_key_id]
}

# During the notice, spot.interruption has the moment the server is deleted
output "worker_spot" {
  value = cubepath_vps.worker.spot
}

# Receive the spot events (notice, interrupted, risk, cancelled) at a signed webhook. The destination is the same
# kind used for Object Storage events.
resource "cubepath_object_storage_event_destination" "spot_hook" {
  name = "spot-hook"
  type = "webhook"
  url  = var.webhook_url
}

resource "cubepath_spot_event_rule" "failover" {
  name             = "failover"
  destination_uuid = cubepath_object_storage_event_destination.spot_hook.id
  events = [
    "vps.spot.interruption_notice",
    "vps.spot.interrupted",
  ]
}
