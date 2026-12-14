# ClickHouse with a read only user that reaches one database.
# Uses the provider, the variable and the PostgreSQL example of main.tf.

data "cubepath_managed_database_plans" "ch" {
  engine        = "clickhouse"
  location_name = "eu-bcn-1"
}

resource "cubepath_managed_database" "analytics" {
  project_id = var.project_id
  name       = "analytics"
  engine     = "clickhouse"
  version    = data.cubepath_managed_database_plans.ch.plans[0].versions[0]
  plan_uuid  = data.cubepath_managed_database_plans.ch.plans[0].uuid
}

resource "cubepath_managed_database_database" "events" {
  managed_database_id = cubepath_managed_database.analytics.id
  name                = "events"
}

resource "cubepath_managed_database_user" "dashboards" {
  managed_database_id = cubepath_managed_database.analytics.id
  username            = "dashboards"
  access_level        = "read" # read, write (default) or admin
  database_scope      = [cubepath_managed_database_database.events.name]
}

# Every address of the cluster (native and https) and the client settings
data "cubepath_managed_database_credentials" "analytics" {
  managed_database_id = cubepath_managed_database.analytics.id
}

output "analytics_endpoints" {
  value = data.cubepath_managed_database_credentials.analytics.endpoints
}
