# Terraform with an API token limited to projects (the kind a project collaborator creates for CI).
#
# Needs provider 0.25.0 or later: the API refuses an older provider with a limited token.
#
# Create the token in the panel (Account > API tokens), limited to the project below and with the scopes
# vps:read, vps:write, network:read, network:write, sshkey:read and sshkey:write. Then:
#
#   export CUBE_API_TOKEN="the limited token"
#
# What changes with a limited token:
#
# - A 404 never removes a resource from the state. It may be outside the projects of the token (for example
#   after a move to another project) and not deleted, and dropping it would make the next apply create and
#   bill a second one. plan, apply and destroy stop with an error that names the resource (the wait that
#   follows a delete accepted by the API is the exception: there a 404 means deleted). If it was deleted on
#   purpose, remove it by hand:
#
#     terraform state rm cubepath_vps.web
#
# - Resources that work on the whole organization answer 403: cubepath_project, cubepath_floating_ip,
#   cubepath_alert_channel, cubepath_ddos_*, the Object Storage event destinations and rules, replication
#   grants and cubepath_spot_event_rule. Use a token that is not limited for them. The list is in the
#   documentation of the provider.
#
# - cubepath_ssh_key creates and deletes keys (only the ones the creator of the token created); it cannot
#   rename one.

terraform {
  required_providers {
    cubepath = {
      source  = "cubepathinc/cubepath"
      version = ">= 0.25.0"
    }
  }
}

provider "cubepath" {}

variable "project_id" {
  description = "A project of the token"
  type        = number
}

resource "cubepath_ssh_key" "ci" {
  name       = "ci-key"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "cubepath_network" "private" {
  project_id = var.project_id
  name       = "ci-network"
  location   = "us-mia-1"
  ip_range   = "10.20.0.0"
  prefix     = 24
  label      = "ci"
}
