# Example: List VPS plans for a location

terraform {
  required_providers {
    cubepath = {
      source  = "cubepathinc/cubepath"
      version = "~> 0.6"
    }
  }
}

provider "cubepath" {}

# Get VPS plans for Miami
data "cubepath_vps_plans" "miami" {
  location = "us-mia-1"
}

# Get VPS plans for Houston
data "cubepath_vps_plans" "houston" {
  location = "us-hou-1"
}

# Plans sold only by period (1, 3, 6 or 12 months) have no hourly price: price_per_hour is null.
# Keep only the plans with an hourly price wherever the price is used in a calculation.
locals {
  miami_hourly_plans   = [for plan in data.cubepath_vps_plans.miami.plans : plan if plan.price_per_hour != null]
  houston_hourly_plans = [for plan in data.cubepath_vps_plans.houston.plans : plan if plan.price_per_hour != null]
}

# Output Miami plans with pricing
output "miami_plans" {
  description = "VPS plans available in Miami (with an hourly price)"
  value = [
    for plan in local.miami_hourly_plans :
    {
      name            = plan.plan_name
      vcpus           = plan.cpu
      ram_gb          = plan.ram / 1024
      storage_gb      = plan.storage
      bandwidth_gb    = plan.bandwidth
      price_per_hour  = plan.price_per_hour
      price_per_month = plan.price_per_hour * 24 * 30
    }
  ]
}

# Output Houston plans
output "houston_plans" {
  description = "VPS plans available in Houston"
  value = [
    for plan in local.houston_hourly_plans :
    format("%s: %d vCPUs, %dGB RAM - $%.4f/h ($%.2f/mo)",
      plan.plan_name,
      plan.cpu,
      plan.ram / 1024,
      plan.price_per_hour,
      plan.price_per_hour * 24 * 30
    )
  ]
}

# Find cheapest plan in Miami
output "cheapest_miami_plan" {
  value = [
    for plan in local.miami_hourly_plans :
    plan if plan.price_per_hour == min(local.miami_hourly_plans[*].price_per_hour...)
  ][0]
}
