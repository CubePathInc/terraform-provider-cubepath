package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
)

func TestBotProtectionRoundTrip(t *testing.T) {
	obj, diags := botProtectionFromAPI(&client.CDNBotProtection{Mode: "challenge", AICrawlers: "block", Available: true})
	if diags.HasError() {
		t.Fatal(diags)
	}
	req, diags := botProtectionRequest(context.Background(), obj)
	if diags.HasError() || req == nil || req.Mode != "challenge" || req.AICrawlers != "block" {
		t.Fatalf("got %+v %v", req, diags)
	}
}

func TestBotProtectionNullWhenTheAPIHasNone(t *testing.T) {
	obj, _ := botProtectionFromAPI(nil)
	if !obj.IsNull() {
		t.Fatal("want null")
	}
	if req, _ := botProtectionRequest(context.Background(), obj); req != nil {
		t.Fatalf("a null attribute must send nothing, got %+v", req)
	}
}

func TestBotProtectionPartialConfigSendsOnlyWhatIsSet(t *testing.T) {
	obj, _ := types.ObjectValue(botProtectionAttrTypes, map[string]attr.Value{
		"mode":        types.StringValue("log"),
		"ai_crawlers": types.StringUnknown(),
	})
	req, diags := botProtectionRequest(context.Background(), obj)
	if diags.HasError() || req.Mode != "log" || req.AICrawlers != "" {
		t.Fatalf("got %+v %v", req, diags)
	}
	body, _ := json.Marshal(client.UpdateCDNZoneRequest{BotProtection: req})
	if string(body) != `{"bot_protection":{"mode":"log"}}` {
		t.Fatalf("got %s", body)
	}
}

func TestBotProtectionRefusesWhatTheAPIRefuses(t *testing.T) {
	for _, v := range [][2]string{{"high", "allow"}, {"off", "maybe"}} {
		obj, _ := types.ObjectValue(botProtectionAttrTypes, map[string]attr.Value{"mode": types.StringValue(v[0]), "ai_crawlers": types.StringValue(v[1])})
		if _, diags := botProtectionRequest(context.Background(), obj); !diags.HasError() {
			t.Fatalf("accepted %v", v)
		}
	}
}

func TestSecurityLevelRequest(t *testing.T) {
	for _, l := range []string{"off", "low", "medium", "high"} {
		req, diags := securityRequest(types.StringValue(l))
		if diags.HasError() || req.Level != l {
			t.Fatalf("%s: %+v %v", l, req, diags)
		}
	}
	for _, l := range []string{"under_attack", "paranoid", ""} {
		if _, diags := securityRequest(types.StringValue(l)); !diags.HasError() {
			t.Fatalf("accepted %q", l)
		}
	}
	if req, diags := securityRequest(types.StringNull()); req != nil || diags.HasError() {
		t.Fatal("null must send nothing")
	}
	body, _ := json.Marshal(client.UpdateCDNZoneRequest{Security: &client.UpdateCDNSecurity{Level: "low"}})
	if string(body) != `{"security":{"level":"low"}}` {
		t.Fatalf("got %s", body)
	}
}

func TestSecurityLevelFromAPI(t *testing.T) {
	if v := securityLevelFromAPI(&client.CDNSecurity{Level: "medium", LevelEffective: "under_attack"}, types.StringUnknown()); v.ValueString() != "medium" {
		t.Fatalf("the level, not the effective level: got %v", v)
	}
	if v := securityLevelFromAPI(nil, types.StringUnknown()); !v.IsNull() {
		t.Fatalf("got %v", v)
	}
}

func TestCacheLimitsFromAPI(t *testing.T) {
	var l client.CDNCacheLimits
	err := json.Unmarshal([]byte(`{"max_object_bytes":104857600,"min_rule_ttl_seconds":null,"cache_rules":{"max":10},"cache_key":{"level":"lists","max_query_params":5,"max_vary_headers":null},"stale":{"max_grace_seconds":60,"max_stale_if_error_seconds":null},"purge":{"per_hour":100,"heavy_per_hour":null},"quota_bytes":null,"analytics_days":7}`), &l)
	if err != nil {
		t.Fatal(err)
	}
	obj, diags := cacheLimitsFromAPI(&l)
	if diags.HasError() {
		t.Fatal(diags)
	}
	a := obj.Attributes()
	if a["max_object_bytes"].(types.Int64).ValueInt64() != 104857600 || !a["min_rule_ttl_seconds"].(types.Int64).IsNull() ||
		a["max_cache_rules"].(types.Int64).ValueInt64() != 10 || a["cache_key_level"].(types.String).ValueString() != "lists" ||
		!a["max_vary_headers"].(types.Int64).IsNull() || a["purge_per_hour"].(types.Int64).ValueInt64() != 100 ||
		!a["quota_bytes"].(types.Int64).IsNull() || a["analytics_days"].(types.Int64).ValueInt64() != 7 {
		t.Fatalf("got %v", obj)
	}
	if null, _ := cacheLimitsFromAPI(nil); !null.IsNull() {
		t.Fatal("want null")
	}
}

func TestZoneDecodesTheNewFields(t *testing.T) {
	var z client.CDNZone
	if err := json.Unmarshal([]byte(`{"uuid":"z","bot_protection":{"mode":"log","ai_crawlers":"allow","available":true,"log_available":false},"security":{"level":"low","level_effective":"low","available":true},"cache_limits":{"max_object_bytes":1}}`), &z); err != nil {
		t.Fatal(err)
	}
	if z.BotProtection.Mode != "log" || z.Security.Level != "low" || *z.CacheLimits.MaxObjectBytes != 1 {
		t.Fatalf("got %+v", z)
	}
}

func TestWAFRuleConfigValidation(t *testing.T) {
	ok := []struct{ typ, action, match string }{
		{"firewall_ip", `{"block_ips":["198.51.100.0/24"]}`, ""},
		{"firewall_ip", `{"block_ips":["198.51.100.0/24"],"action":"allow"}`, ""},
		{"firewall_ua", `{"block_uas":["curl"],"action":"challenge"}`, ""},
		{"firewall_asn", `{"block_asns":[1],"action":"challenge"}`, ""},
		{"bypass", `{"skip":["under_attack","managed_waf","rate_limit","bot_protection","reputation"]}`, `{"path_pattern":"/api/*"}`},
		{"rate_limit", `{"requests":10,"period":300,"by":"ja4","count_status":[401,403],"action":"challenge","mitigation_timeout":0}`, `{"ja4":["t13d1516h2_8daaf6152771_02713d6af862"]}`},
		{"rate_limit", `{"requests":10,"period":10,"by":"ip"}`, ""},
		{"js_challenge", `{"enabled":true,"difficulty":14,"ttl":600}`, ""},
	}
	for _, c := range ok {
		if a, m := validateWAFRuleConfig(c.typ, c.action, c.match); len(a)+len(m) != 0 {
			t.Fatalf("%s %s: %v %v", c.typ, c.action, a, m)
		}
	}
	bad := []struct{ typ, action, match, want string }{
		{"firewall_ip", `{"action":"drop"}`, "", "action of a firewall_ip"},
		{"firewall_ua", `{"action":"allow"}`, "", "action of a firewall_ua"},
		{"bypass", `{"skip":["waf"]}`, "", `skip "waf"`},
		{"rate_limit", `{"by":"mac"}`, "", "by must be"},
		{"rate_limit", `{"period":30}`, "", "period must be"},
		{"rate_limit", `{"count_status":[99]}`, "", "count_status 99"},
		{"rate_limit", `{"action":"allow"}`, "", "action of a rate_limit"},
		{"firewall_ip", `[1]`, "", "JSON object"},
		{"firewall_ip", `{}`, `{"ja4":["T13D1516H2_8daaf6152771_02713d6af862"]}`, "ja4"},
		{"firewall_ip", `{}`, `{"ja4":[]}`, "1 to 100"},
	}
	for _, c := range bad {
		a, m := validateWAFRuleConfig(c.typ, c.action, c.match)
		if got := strings.Join(append(a, m...), " "); !strings.Contains(got, c.want) {
			t.Fatalf("%s %s %s: want %q, got %q", c.typ, c.action, c.match, c.want, got)
		}
	}
}
