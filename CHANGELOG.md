# Changelog

## 0.28.0 (2026-12-25)

- `cubepath_stream_library.project_id` now says that each project with Stream has its own storage, so libraries can live in different projects (changing it still forces a new library).
- `cubepath_stream_library` gets an optional `drm` block (`systems`: any of `widevine`, `playready`, `fairplay`; all three
  when omitted) and the data source reads it. The block turns DRM on for the videos encoded from then on and removing it
  turns it off. It needs the `video_drm` permission of the organization; without it the API refuses the block.

## 0.27.0 (2026-12-24)

- New resource `cubepath_stream_library` for CubePath Stream, the video product: a library with its own delivery
  domain, `protection` (`signed` or `public`), encoding `resolutions`, `allowed_domains` (the sites that may embed the
  player) and a `player` block for the appearance of the embedded player (`lang`, `color`, `controls`,
  `controls_off`, `rates`, `compact`). `name`, `protection`, `resolutions`, `allowed_domains` and `player` change in
  place; `project_id` forces a new library because the API cannot move one. Computed: `id`/`uuid`, `status`,
  `delivery_host`, `embed_base_url` and `created_at`. Import with the library UUID.
  - Create waits (up to 15 minutes) until the hidden bucket, key and CDN zone are provisioned and the library is
    `active`; a library that ends `failed` is an error. The ID is saved before the wait.
  - Destroy waits for the `deleting` state (up to 30 minutes): a library with videos has them purged first. A 409 from
    the API is shown with its message and what to do (a library that holds videos withdrawn by CubePath cannot be
    deleted until support releases them). A library that is still provisioning is waited for first.
  - Videos are not Terraform resources: uploads are binary and transient. Use cubecli, the API or the MCP server. The
    watermark is an image and is read-only here (`cubepath_stream_library` data source).
- New data sources `cubepath_stream_library` (by `uuid` or `name`, with allowed domains, player, watermark and video
  count) and `cubepath_stream_libraries` (the list; it has no allowed domains or player, as the API list has none).
- New example: `examples/21-stream`.

## 0.26.0 (2026-12-24)

- API tokens limited to projects. The API marks every answer to such a token with the header
  `X-CubePath-Limited: projects` (REST and GraphQL); the provider notes it on any answer and keeps it for the whole run.
  With a limited token a 404 is **always an error**: `terraform plan`, `apply` and `destroy` stop with
  "`<resource>` not found or outside the projects of this token; if it was deleted on purpose, run terraform state rm"
  instead of removing the resource from the state. A resource can leave the projects of the token without being
  deleted (for example after a move to another project), and dropping it would make the next apply create, and bill,
  a second one. This covers the 404 of every read and delete of every resource, and the waits for a baremetal or for
  a status (create, power) to be reached. The one exception is the wait that follows a delete: when the API accepted
  our own DELETE in the same operation (a 2xx), a 404 in the wait that polls for the deletion means "deleted" and
  `terraform destroy` finishes without error and removes the resource from the state. It applies to `cubepath_vps`,
  `cubepath_kubernetes_cluster`, `cubepath_managed_database` and its topics, ACLs, databases and users,
  `cubepath_object_storage_bucket`, access keys, replications and event rules. A 404 in a read, in the DELETE call
  itself, or in the wait after a 409 (a delete that somebody else started) is still an error. With a token that is
  not limited nothing changes. The API refuses a provider older than 0.26.0 with a limited token, and a provider
  built without a version (a development build, `dev`) counts as older: it is refused as well.
- Resources that work on the whole organization answer 403 to a limited token: `cubepath_project`,
  `cubepath_floating_ip`, `cubepath_alert_channel`, `cubepath_ddos_*`, the Object Storage event destinations, event rules
  and replication grants, `cubepath_spot_event_rule` and the transcoder data sources. The list is generated from the
  route table of the API (`scripts/limited_token_resources.py`), published in the provider documentation and noted in
  the description of each of those resources. `cubepath_ssh_key` creates and deletes keys with a limited token (only
  the ones created by the creator of the token) but cannot rename one. `cubepath_alert_rule` needs the channel IDs
  known beforehand, because a limited token cannot list channels. New example: `examples/20-limited-token`.
- A 404 is now recognized in wrapped errors too (`errors.As`) in the places that read the error by type assertion.

## 0.25.0 (2026-12-23)

- `cubepath_vps_plans`: `price_per_hour` is now null (not 0) for a plan sold only by period (1, 3, 6 or 12 months),
  which has no hourly price. The examples that pick the cheapest plan skip the plans without an hourly price.

## 0.24.1 (2026-12-22)

- `cubepath_managed_database.allowed_cidrs`: the plan now accepts up to 256 networks, as the API and the attribute
  description say. It still stopped at 32 and refused a larger set before calling the API.

## 0.24.0 (2026-12-19)

- `cubepath_alert_channel`: new channel types `teams`, `telegram`, `pagerduty`, `squadcast` and
  `signed_webhook` (the type list is now email, slack, discord and these five). New optional attributes: `routing_key`
  (pagerduty), `bot_token` and `chat_id` (telegram), `auth_token` (signed_webhook), `region` (pagerduty), `severity`
  (pagerduty, squadcast, signed_webhook) and `lang`; `webhook_url` now also serves squadcast,
  signed_webhook and teams. `routing_key`, `bot_token`, `auth_token` and `webhook_url` are `Sensitive`. The plan fails
  early when an attribute does not belong to the type or a required one is missing.
- `cubepath_alert_channel.signing_secret` (new, computed, `Sensitive`): the `whsec_` secret of a `signed_webhook`
  channel. The API shows it once, when the channel is created, so it is kept in the state and is empty after an import.
- The API shows channel secrets masked. A read now compares the masked tail with the one of the configured value: a
  secret changed outside Terraform shows as a difference and the next apply sends it again. Leaving `region` or
  `severity` out and reading the API default back is not a difference.

## 0.23.0 (2026-12-18)

- `cubepath_managed_database`: new optional `allowed_cidr_lists` (set of Managed List UUIDs of kind `ip`, at most 10)
  and read-only `allowed_cidrs_effective` (what the firewall applies: `allowed_cidrs` plus the items of the lists).
  `allowed_cidrs` now holds only the networks you typed. The lists can be changed in place; editing a list updates the
  databases that use it. Needs the API with Managed Lists as allowed networks.

## 0.22.0 (2026-12-15)

- `cubepath_object_storage_usage` reads from the public GraphQL API (`objectStorageUsage`, `POST /graphql`) instead
  of `GET /object-storage/usage`, which is being retired. The attributes are the same; the provider needs no new
  configuration (same API token and `base_url`). There is no fallback to the REST route: if GraphQL
  fails, the data source fails with the API's message. Upgrade before the route is removed.
- Every request to the API, REST and GraphQL, carries `X-CubePath-Client: terraform-provider-cubepath/<version>`
  next to the existing `User-Agent`.

## 0.21.1 (2026-12-14)

- The provider refuses a request path that could reach another endpoint before sending it: the path must start with
  a slash and must not hold `.` or `..` segments, a fragment, a backslash or control characters, written as they are
  or percent-encoded, nor a literal space. An identifier with one of them in a resource or data source now fails with
  an error instead of calling a different route.

## 0.21.0 (2026-12-14)

- `cubepath_baremetal`: new optional `billing_period` (`monthly`, `quarterly`, `semiannually` or `yearly`; default
  `monthly`): the months paid up front when the server is ordered, renewed at the same period. It is sent when the
  server is created and read back from the API (`pricing.billing_period`), so imports and drift show the real period.
  It cannot be changed once the server exists: a change fails the plan with an error (it never replaces the server).
  Servers are paid by card from Terraform; bank transfer orders are not supported by the resource.
- `cubepath_baremetal_models`: each model has a new `prices` list (`period`, `months`, `price` = USD total of the whole
  period, `setup_fee`, `monthly_equivalent`, `discount_percent`). A period is on sale only if it is in the list.
  `discount_value` and `discount_type` are deprecated: they are always 0 and `fixed`.

## 0.20.0 (2026-12-14)

- `cubepath_ddos_protection_profile`: new optional `udp_src_pps` (the per source UDP limit of
  `udp_validation_level` 1 and 2: 100 to 65534, not above `udp_threshold_pps`, 0 or not set for the default, a
  quarter of `udp_threshold_pps` with a minimum of 100) and the read only `udp_validation_level_2_allowed`.
  When `udp_src_pps` is not set it is not sent and the stored value stays as it is; set 0 to go back to the default.
  The `udp_validation_level` description now explains 0 (off), 1 (per source limit, only under a UDP attack) and
  2 (strict, only with always-on mitigation).
- `cubepath_ddos_protection_profile`: destroying a profile that had always-on mitigation also sets
  `udp_validation_level` to 0 first, as level 2 is only accepted with always-on.

## 0.19.0 (2026-12-13)

- `cubepath_alert_rule`: `target_type` and `metric_type` no longer have a closed list in the provider. The API checks
  them when the rule is applied, so new targets (Kubernetes clusters, load balancers, NAT gateways, CDN zones, managed
  databases) and new signals work without updating the provider. The alert catalog of the API lists what can be watched.
- `cubepath_alert_rule`: `operator` and `threshold` are optional. A threshold signal still needs both; a state signal
  (for example `node_memory_pressure` of a Kubernetes cluster) has a fixed condition, so leave them out and the rule
  reads back `eq` and `1`. Existing rules keep their state untouched.
- `cubepath_alert_rule`: new read only `rule_kind` attribute (`threshold` or `state`), and `target_name` is filled for
  managed databases, Kubernetes clusters, load balancers, NAT gateways and CDN zones as well as buckets.

## 0.18.0 (2026-12-13)

- Spot instances. `cubepath_vps` has a new read only `spot` attribute, null unless the plan is a spot plan: its
  `interruption` (`id`, `action`, `notice_at`, `action_at`, `hard_stop_at`) holds the notice while there is one, and
  `interruption_risk` is `normal` or `elevated`. An interrupted spot VPS is deleted; the next `terraform plan` drops it
  from the state and `terraform apply` creates it again.
- `cubepath_vps_plans` data source: new `spot` attribute on each plan. The data source now reads `GET /vps/plans`
  instead of `GET /pricing`, which does not carry the spot flag.
- New `cubepath_spot_event_rule` resource: sends the spot events (`vps.spot.interruption_notice`,
  `vps.spot.interrupted`, `vps.spot.interruption_risk`, `vps.spot.interruption_cancelled`) of the organization, or of
  one project, to an event destination (`cubepath_object_storage_event_destination`). Import with the rule UUID.

## 0.17.0 (2026-12-11)

- New `cubepath_managed_database_topic` and `cubepath_managed_database_acl` resources for Apache Kafka. A topic takes
  `partitions` (they can grow, never shrink), `retention_ms`, `retention_bytes`, `cleanup_policy` and
  `max_message_bytes`; a user can do nothing until it has an ACL rule.
- `cubepath_managed_database`: the engines `clickhouse` and `kafka`; new `allowed_cidrs` attribute to limit the
  networks that can connect (omit it to accept any address); versions are series such as `8.4` or `17` (see the
  `versions` of the plans data source) and `replicas` is 1 (default) or 3.
- `cubepath_managed_database`: the backup policy works again. The provider sent `backup_schedule_cron` and
  `backup_enabled`, which the API refuses because backups are always on. Use `backup_hour_utc` (0 to 23) and
  `backup_retention_days` (1 to 30, 1 to 25 for clickhouse and kafka). `backup_enabled` is now read only and `backup_schedule_cron` is gone.
- `cubepath_managed_database_acl`: the `admin` role does not create, change or delete topics; the topic resource does.
  A database holds at most 6000 topics.
- `cubepath_managed_database_user`: `access_level` (read, write or admin) and `database_scope` for ClickHouse,
  changeable in place.
- `cubepath_managed_database_credentials`: new `endpoints` (every address with role, protocol, port and TLS),
  `connection_options` and `read_host`. For Kafka, the endpoints include the Schema Registry and the new
  `schema_registry_url` attribute has its URL (same username and password, HTTP Basic).
- `cubepath_managed_database_plans`: new `versions` and `limits` per plan.
- The managed database example uses versions and replicas the API accepts, and has ClickHouse and Kafka examples.

## 0.16.0 (2026-12-09)

- `cubepath_dns_zone` and the `cubepath_dns_zones` data source: new read only `verification_txt_name` and
  `verification_txt_value` attributes with the TXT record that proves you own the domain (null when no proof is
  needed). Publish it in the DNS that serves the domain now, then verify the zone.
- A 429 from the API is no longer retried blindly. The provider waits for the `Retry-After` the API sends (up to 30
  seconds) and retries; if the wait is longer, or the retries run out, it stops and shows the API's own message (for
  example the daily limit of floating IP releases) instead of `max retries exceeded`. Retries of 5xx errors are
  unchanged.

## 0.15.0 (2026-12-05)

- `cubepath_kubernetes_kubeconfig`: its value changes when the cluster's kubeconfig is regenerated (panel, API or
  `cubecli kubernetes kubeconfig regenerate`) and at its yearly automatic renewal, 30 days before it expires.
  Anything configured from it (a `kubernetes` or `helm` provider, outputs, files) has to be applied again. The README
  called it `cubepath_kubeconfig`.

## 0.14.0 (2026-12-05)

- `cubepath_cdn_zone`: new `bot_protection` attribute (`mode` off, log, challenge or block; `ai_crawlers` allow or
  block), `security_level` attribute (off, low, medium or high; the under attack mode is not a level) and read only
  `cache_limits` attribute with the cache limits CubePath sets for the zone (null = not limited). If omitted, the
  current settings are kept.
- `cubepath_cdn_waf_rule`: `action_config` and `match_conditions` stay free JSON, now checked before the plan for the
  `action` of firewall and rate limit rules (block, challenge, allow), the five `skip` values of bypass rules,
  the `by`, `period` and `count_status` of rate limits and `ja4` fingerprints. Documented with examples.
- The provider is built with Go 1.25.5 (it was 1.21) and `golang.org/x/crypto` 0.55.0, so its connections to the
  CubePath API negotiate the post-quantum key exchange X25519MLKEM768. Building it from source now needs Go 1.25.5
  or later.

## 0.13.0 (2026-11-25)

- `cubepath_cdn_zone`: new `managed_waf` attribute (`mode` off or log, `level` 1 or 2, `exclude_rule_ids`,
  `exclude_categories`) for the managed WAF in detection mode. It logs what its rule set finds and blocks
  nothing. It is a nested attribute (`managed_waf = { ... }`), not a block. If omitted, the current setting is kept.

## 0.12.0 (2026-11-12)

### Breaking changes

The CubePath API now names a baremetal server only by its uuid: server numbers are no longer
accepted or returned anywhere. Every attribute that held a server number holds the uuid now.

- `cubepath_baremetal`: `id` is the server uuid (it was the server number) and `uuid` carries
  the same value. Import takes the uuid only. A state written by an earlier version keeps the
  number in `id` and cannot be read any more: the plan fails with "Baremetal ID is a server
  number". For each such server run

  ```shell
  terraform state rm cubepath_baremetal.<name>
  terraform import cubepath_baremetal.<name> <uuid>
  ```

  with the uuid shown in the CubePath dashboard or by `cubecli baremetal list`. Nothing is
  changed on the server. As after any import of a baremetal server, the next plan shows an
  in-place update of that resource: it only records the password, which import cannot read,
  in the state.
- `cubepath_baremetal`: a server that is no longer found in any project is a read error instead
  of a removal from the state, so the next plan never deploys (and bills) a second server. If
  it was cancelled on purpose, remove it with `terraform state rm`.
- `cubepath_floating_ip`: `assign_baremetal_id` is a string with the server uuid (it was a
  number). The state is upgraded on its own (schema version 1), but the provider cannot turn the
  stored number into the uuid, because the API no longer knows numbers: the number is kept as
  text, and the next refresh replaces it with the uuid the API reports for the address. Write
  the uuid in the configuration (or `cubepath_baremetal.<name>.id`) and the plan shows no
  change: the address is not moved. A number in the configuration fails validation.
- `cubepath_network_route.next_hop_target`, `cubepath_network_bgp_peer.peer_target`,
  `cubepath_lb_target.target_id` and `cubepath_alert_rule.target_id` take the server uuid when
  the type is `baremetal`, and a number fails validation before any request. The refresh
  replaces the number kept by an earlier version with the uuid the API returns, so a
  configuration that names the uuid (or `cubepath_baremetal.<name>.id`) shows no change and
  nothing is replaced. Write the uuid in lower case, as the API returns it: these attributes
  force a new resource when they change.
