# Example: Deploy a Baremetal Server

terraform {
  required_providers {
    cubepath = {
      source  = "cubepathinc/cubepath"
      version = "~> 0.6"
    }
  }
}

provider "cubepath" {}

# Create SSH key
resource "cubepath_ssh_key" "main" {
  name       = "baremetal-key"
  public_key = file("~/.ssh/id_rsa.pub")
}

# Create project
resource "cubepath_project" "main" {
  name        = "baremetal-project"
  description = "Baremetal server deployment"
}

# Deploy Baremetal server
resource "cubepath_baremetal" "web" {
  hostname    = "web-server"
  project_id  = cubepath_project.main.id
  location    = "us-mia-1"
  model_name  = "c1.metal.plus"
  os_name     = "debian-12"
  password    = "SecurePassword123!"
  ssh_key_ids = [tonumber(cubepath_ssh_key.main.id)]

  # Optional: custom user (defaults to root)
  # user = "admin"

  # Optional: months paid up front and renewed at the same period: monthly (default),
  # quarterly, semiannually or yearly. The prices are in data.cubepath_baremetal_models.
  # It cannot be changed once the server exists. Always paid by card (no bank transfer).
  # billing_period = "quarterly"

  # Optional: disk layout
  # disk_layout_name = "raid1"

  # Optional: enable monitoring
  monitoring_enable = true

  # Optional: power state control
  power_state = "running"

  timeouts {
    create = "30m"
    delete = "10m"
  }
}

# Outputs
# The server uuid: use it in assign_baremetal_id, next_hop_target, peer_target, lb target_id and alert target_id.
output "baremetal_id" {
  value = cubepath_baremetal.web.id
}

output "baremetal_uuid" {
  value = cubepath_baremetal.web.uuid
}

output "baremetal_ip" {
  value = cubepath_baremetal.web.main_ip
}

output "baremetal_ipv6" {
  value = cubepath_baremetal.web.ipv6
}

output "baremetal_status" {
  value = cubepath_baremetal.web.status
}

output "baremetal_cpu" {
  value = cubepath_baremetal.web.cpu
}

output "baremetal_ram" {
  value = "${cubepath_baremetal.web.ram} GB"
}

output "baremetal_storage" {
  value = cubepath_baremetal.web.disk_size
}
