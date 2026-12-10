# Changelog

## Unreleased

- `cubepath_ddos_protection_profile`: new optional `udp_src_pps` (the per source UDP limit of
  `udp_validation_level` 1 and 2: 100 to 65534, not above `udp_threshold_pps`, 0 or not set for the default, a
  quarter of `udp_threshold_pps` with a minimum of 100) and the read only `udp_validation_level_2_allowed`.
  When `udp_src_pps` is not set it is not sent and the stored value stays as it is; set 0 to go back to the default.
  The `udp_validation_level` description now explains 0 (off), 1 (per source limit, only under a UDP attack) and
  2 (strict, only with always-on mitigation).
- `cubepath_ddos_protection_profile`: destroying a profile that had always-on mitigation also sets
  `udp_validation_level` to 0 first, as level 2 is only accepted with always-on.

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
