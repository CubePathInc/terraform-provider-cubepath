package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// channelConfigValue builds a configuration for the channel schema with the given attributes set.
func channelConfigValue(t *testing.T, set map[string]string) tfsdk.Config {
	t.Helper()
	var resp resource.SchemaResponse
	(&alertChannelResource{}).Schema(context.Background(), resource.SchemaRequest{}, &resp)
	typ := resp.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	for name, v := range set {
		vals[name] = tftypes.NewValue(tftypes.String, v)
	}
	return tfsdk.Config{Schema: resp.Schema, Raw: tftypes.NewValue(typ, vals)}
}

func validateChannel(t *testing.T, set map[string]string) (errs map[string]bool) {
	t.Helper()
	resp := &resource.ValidateConfigResponse{}
	(&alertChannelResource{}).ValidateConfig(context.Background(),
		resource.ValidateConfigRequest{Config: channelConfigValue(t, set)}, resp)
	errs = map[string]bool{}
	for _, d := range resp.Diagnostics.Errors() {
		errs[d.Summary()] = true
	}
	return errs
}

func TestAlertChannelValidateConfigPerType(t *testing.T) {
	good := []map[string]string{
		{"type": "email"},
		{"type": "slack", "webhook_url": "https://hooks.slack.com/services/T0/B0/x"},
		{"type": "discord", "webhook_url": "https://discord.com/api/webhooks/1/x"},
		{"type": "pagerduty", "routing_key": "0123456789abcdef0123456789abcdef", "region": "eu", "severity": "critical", "lang": "es"},
		{"type": "squadcast", "webhook_url": "https://api.squadcast.com/x", "severity": "info"},
		{"type": "betterstack", "webhook_url": "https://uptime.betterstack.com/api/v1/incoming-webhook/x", "lang": "en"},
		{"type": "signed_webhook", "webhook_url": "https://example.com/hook", "auth_token": "t", "severity": "auto"},
		{"type": "teams", "webhook_url": "https://example.webhook.office.com/x", "lang": "en"},
		{"type": "telegram", "bot_token": "123456:abcdefghijklmnopqrstuvwxyz0123456789", "chat_id": "-100123"},
	}
	for _, set := range good {
		if errs := validateChannel(t, set); len(errs) != 0 {
			t.Errorf("%s: unexpected errors %v", set["type"], errs)
		}
	}

	bad := []struct {
		set  map[string]string
		want string
	}{
		{map[string]string{"type": "email", "webhook_url": "https://x"}, "webhook_url not allowed"},
		{map[string]string{"type": "slack"}, "Missing webhook_url"},
		{map[string]string{"type": "slack", "webhook_url": "https://x", "severity": "info"}, "severity not allowed"},
		{map[string]string{"type": "discord", "webhook_url": "https://x", "lang": "en"}, "lang not allowed"},
		{map[string]string{"type": "pagerduty"}, "Missing routing_key"},
		{map[string]string{"type": "pagerduty", "routing_key": "k", "webhook_url": "https://x"}, "webhook_url not allowed"},
		{map[string]string{"type": "squadcast", "webhook_url": "https://x", "region": "eu"}, "region not allowed"},
		{map[string]string{"type": "teams", "webhook_url": "https://x", "severity": "info"}, "severity not allowed"},
		{map[string]string{"type": "signed_webhook"}, "Missing webhook_url"},
		{map[string]string{"type": "telegram", "bot_token": "t"}, "Missing chat_id"},
		{map[string]string{"type": "telegram", "chat_id": "1"}, "Missing bot_token"},
		{map[string]string{"type": "telegram", "bot_token": "t", "chat_id": "1", "auth_token": "x"}, "auth_token not allowed"},
		{map[string]string{"type": "betterstack", "webhook_url": "https://x", "routing_key": "k"}, "routing_key not allowed"},
	}
	for _, c := range bad {
		if errs := validateChannel(t, c.set); !errs[c.want] {
			t.Errorf("%v: want error %q, got %v", c.set, c.want, errs)
		}
	}
}

func TestAlertChannelTypeAndEnumValidators(t *testing.T) {
	var resp resource.SchemaResponse
	(&alertChannelResource{}).Schema(context.Background(), resource.SchemaRequest{}, &resp)
	for _, id := range []string{"email", "slack", "discord", "teams", "telegram", "pagerduty", "squadcast", "betterstack", "signed_webhook"} {
		if _, ok := alertChannelTypes[id]; !ok {
			t.Errorf("type %s is missing", id)
		}
	}
	if len(alertChannelTypes) != 9 {
		t.Errorf("want 9 types, got %d", len(alertChannelTypes))
	}
	for _, name := range []string{"webhook_url", "routing_key", "bot_token", "auth_token", "signing_secret"} {
		if !resp.Schema.Attributes[name].IsSensitive() {
			t.Errorf("%s must be sensitive", name)
		}
	}
	for _, name := range []string{"chat_id", "region", "severity", "lang"} {
		if resp.Schema.Attributes[name].IsSensitive() {
			t.Errorf("%s is not a secret", name)
		}
	}
	sec := resp.Schema.Attributes["signing_secret"]
	if !sec.IsComputed() || sec.IsOptional() || sec.IsRequired() {
		t.Error("signing_secret must be computed only")
	}
}

func TestMaskAlertSecretMatchesTheAPI(t *testing.T) {
	cases := []struct{ name, value, want string }{
		{"webhook_url", "https://hooks.slack.com/services/T0/B0/AbCd", "https://hooks.slack.com/***AbCd"},
		{"routing_key", "0123456789abcdef0123456789abcdef", "****cdef"},
		{"bot_token", "123456:abcdefghijklmnopqrstuvwxyz", "****wxyz"},
		{"auth_token", "short", "********"},
		{"auth_token", "exactly16chars!!", "****rs!!"},
	}
	for _, c := range cases {
		if got := maskAlertSecret(c.name, c.value); got != c.want {
			t.Errorf("%s %q: got %q want %q", c.name, c.value, got, c.want)
		}
	}
}

func TestMapAlertChannelKeepsSecretsAndReadsPublicFields(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef"
	state := alertChannelModel{
		Type: types.StringValue("pagerduty"), RoutingKey: types.StringValue(key),
		Region: types.StringNull(), Severity: types.StringNull(),
		SigningSecret: types.StringUnknown(),
	}
	ch := &client.AlertChannel{ID: "c1", Name: "oncall", Type: "pagerduty", Enabled: true,
		Config: map[string]string{"routing_key": "****cdef", "region": "us", "severity": "auto"}}

	mapAlertChannel(&state, ch, true)
	if state.RoutingKey.ValueString() != key {
		t.Errorf("the secret must stay: %q", state.RoutingKey.ValueString())
	}
	if !state.Region.IsNull() || !state.Severity.IsNull() {
		t.Errorf("the API defaults must not show as a difference: %+v", state)
	}
	if !state.SigningSecret.IsNull() {
		t.Errorf("signing_secret must end known: %+v", state.SigningSecret)
	}

	// a value set outside Terraform shows
	ch.Config["region"] = "eu"
	mapAlertChannel(&state, ch, true)
	if state.Region.ValueString() != "eu" {
		t.Errorf("region drift not shown: %+v", state.Region)
	}

	// the key was replaced outside Terraform: the masked tail changed
	ch.Config["routing_key"] = "****9999"
	mapAlertChannel(&state, ch, true)
	if state.RoutingKey.ValueString() != "****9999" {
		t.Errorf("secret drift not shown: %q", state.RoutingKey.ValueString())
	}

	// a write response does not run the drift check
	state.RoutingKey = types.StringValue(key)
	ch.Config = map[string]string{}
	mapAlertChannel(&state, ch, false)
	if state.RoutingKey.ValueString() != key {
		t.Error("a write must keep the configured secret")
	}
}

func TestMapAlertChannelImportLeavesSecretsEmptyAndSigningSecretFromCreate(t *testing.T) {
	state := alertChannelModel{SigningSecret: types.StringUnknown()}
	secret := "whsec_abc"
	ch := &client.AlertChannel{ID: "c2", Name: "hook", Type: "signed_webhook", Enabled: true, SigningSecret: &secret,
		Config: map[string]string{"webhook_url": "https://example.com/***hook", "severity": "critical", "auth_token": "****1234"}}
	mapAlertChannel(&state, ch, false)
	if state.SigningSecret.ValueString() != "whsec_abc" {
		t.Errorf("signing secret: %+v", state.SigningSecret)
	}
	if !state.WebhookURL.IsNull() || !state.AuthToken.IsNull() {
		t.Error("an import leaves secrets empty")
	}
	if state.Severity.ValueString() != "critical" {
		t.Errorf("severity: %+v", state.Severity)
	}
	// a later read keeps the secret shown at creation
	ch.SigningSecret = nil
	mapAlertChannel(&state, ch, true)
	if state.SigningSecret.ValueString() != "whsec_abc" {
		t.Error("the signing secret must stay in state")
	}
}

func TestMapAlertChannelSecretRemovedOutsideTerraform(t *testing.T) {
	state := alertChannelModel{AuthToken: types.StringValue("token"), WebhookURL: types.StringValue("https://example.com/hook")}
	ch := &client.AlertChannel{ID: "c3", Name: "hook", Type: "signed_webhook", Enabled: true,
		Config: map[string]string{"webhook_url": maskAlertSecret("webhook_url", "https://example.com/hook")}}
	mapAlertChannel(&state, ch, true)
	if !state.AuthToken.IsNull() {
		t.Error("an optional secret the API no longer has must leave the state")
	}
	if state.WebhookURL.ValueString() != "https://example.com/hook" {
		t.Error("the unchanged URL must stay")
	}
}

func TestAlertChannelConfigRequests(t *testing.T) {
	plan := alertChannelModel{
		RoutingKey: types.StringValue("k"), Region: types.StringValue("eu"),
		WebhookURL: types.StringNull(), Severity: types.StringNull(),
	}
	cfg := channelConfig(&plan)
	if len(cfg) != 2 || cfg["routing_key"] != "k" || cfg["region"] != "eu" {
		t.Errorf("create config: %v", cfg)
	}
	if channelConfig(&alertChannelModel{WebhookURL: types.StringNull()}) != nil {
		t.Error("an email channel sends no config")
	}

	state := alertChannelModel{
		RoutingKey: types.StringValue("k"), Region: types.StringValue("eu"), Severity: types.StringValue("info"),
		WebhookURL: types.StringNull(),
	}
	newPlan := alertChannelModel{
		RoutingKey: types.StringValue("k"), Region: types.StringNull(), Severity: types.StringValue("critical"),
		WebhookURL: types.StringNull(),
	}
	ch := channelConfigChanges(&newPlan, &state)
	if len(ch) != 2 || ch["region"] != "" || ch["severity"] != "critical" {
		t.Errorf("update config: %v", ch)
	}
	if _, ok := ch["routing_key"]; ok {
		t.Error("an unchanged secret is not sent again")
	}
	if channelConfigChanges(&state, &state) != nil {
		t.Error("no change, no config")
	}
}

func TestAlertChannelClientDecodesSigningSecret(t *testing.T) {
	var ch client.AlertChannel
	body := `{"id":"x","name":"n","type":"signed_webhook","enabled":true,"config":{"webhook_url":"https://e.com/***abcd","severity":"auto"},"signing_secret":"whsec_z","warnings":[],"health":{}}`
	if err := json.Unmarshal([]byte(body), &ch); err != nil {
		t.Fatal(err)
	}
	if ch.SigningSecret == nil || *ch.SigningSecret != "whsec_z" {
		t.Errorf("signing secret: %+v", ch.SigningSecret)
	}
	body = `{"id":"x","name":"n","type":"slack","enabled":true,"config":{"webhook_url":"https://h/***abcd"},"signing_secret":null}`
	ch = client.AlertChannel{}
	if err := json.Unmarshal([]byte(body), &ch); err != nil || ch.SigningSecret != nil {
		t.Errorf("null signing secret: %v %+v", err, ch.SigningSecret)
	}
}
