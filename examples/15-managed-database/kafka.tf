# Apache Kafka with a topic and a user that can only read it.
# Uses the provider and the variable of main.tf.

data "cubepath_managed_database_plans" "kafka" {
  engine        = "kafka"
  location_name = "eu-bcn-1"
}

resource "cubepath_managed_database" "events" {
  project_id = var.project_id
  name       = "events-bus"
  engine     = "kafka"
  version    = data.cubepath_managed_database_plans.kafka.plans[0].versions[0]
  plan_uuid  = data.cubepath_managed_database_plans.kafka.plans[0].uuid
}

resource "cubepath_managed_database_topic" "orders" {
  managed_database_id = cubepath_managed_database.events.id
  name                = "orders"
  partitions          = 6         # can grow later, never shrink
  retention_ms        = 604800000 # 7 days
  cleanup_policy      = "delete"
}

resource "cubepath_managed_database_user" "billing" {
  managed_database_id = cubepath_managed_database.events.id
  username            = "billing"
}

# A user can do nothing until it has a rule
resource "cubepath_managed_database_acl" "billing_reads_orders" {
  managed_database_id = cubepath_managed_database.events.id
  user_id             = cubepath_managed_database_user.billing.id
  role                = "consumer"
  topic_pattern_type  = "literal"
  topic_pattern       = cubepath_managed_database_topic.orders.name
  group_pattern_type  = "prefixed" # consumer groups it can use
  group_pattern       = "billing-"
}

data "cubepath_managed_database_credentials" "events" {
  managed_database_id = cubepath_managed_database.events.id
}

# Bootstrap, broker and Schema Registry addresses, plus security_protocol and sasl_mechanism
output "events_endpoints" {
  value = data.cubepath_managed_database_credentials.events.endpoints
}

output "events_connection_options" {
  value = data.cubepath_managed_database_credentials.events.connection_options
}

# https://host:8081, same username and password as the database
output "events_schema_registry_url" {
  value = data.cubepath_managed_database_credentials.events.schema_registry_url
}
