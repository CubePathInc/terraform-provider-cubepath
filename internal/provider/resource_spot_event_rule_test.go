package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestValidateSpotEvents(t *testing.T) {
	if d := validateSpotEvents([]string{"vps.spot.interruption_notice", "vps.spot.interrupted", "vps.spot.interruption_risk", "vps.spot.interruption_cancelled"}); d.HasError() {
		t.Fatal(d)
	}
	for _, bad := range [][]string{nil, {"notice"}, {"object.created"}} {
		if d := validateSpotEvents(bad); !d.HasError() {
			t.Fatalf("%v must be rejected", bad)
		}
	}
}

func TestValidateSpotRuleName(t *testing.T) {
	for _, ok := range []string{"failover", "my rule-1", "a", strings.Repeat("a", 64)} {
		if d := validateSpotRuleName(ok); d.HasError() {
			t.Fatalf("%q must be accepted: %v", ok, d)
		}
	}
	for _, bad := range []string{"", "   ", strings.Repeat("a", 65), "-rule", "rule-", "a--b", "rule_1", "rule.1", "rule\n"} {
		if d := validateSpotRuleName(bad); !d.HasError() {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestSpotEventRuleMappingAndUpdate(t *testing.T) {
	ctx := context.Background()
	var diags diag.Diagnostics
	project := 7
	created := "2026-12-10T10:00:00Z"
	var state spotEventRuleModel
	rule := &client.SpotEventRule{
		UUID: "r1", Name: "failover", DestinationUUID: "d1", Events: []string{client.SpotEventInterrupted},
		ProjectID: &project, Enabled: true, CreatedAt: &created,
	}
	diags.Append(mapSpotEventRule(ctx, &state, rule)...)
	if diags.HasError() || state.ID.ValueString() != "r1" || state.ProjectID.ValueInt64() != 7 || state.CreatedAt.ValueString() != created {
		t.Fatalf("mapped %+v %v", state, diags)
	}
	rule.ProjectID = nil
	diags.Append(mapSpotEventRule(ctx, &state, rule)...)
	if !state.ProjectID.IsNull() {
		t.Fatalf("an organization wide rule has a null project: %+v", state.ProjectID)
	}

	plan := state
	if upd := spotEventRuleUpdate(ctx, plan, state, &diags); upd.Name != nil || upd.Events != nil || upd.Enabled != nil {
		t.Fatalf("no change must send nothing: %+v", upd)
	}
	plan.Events, _ = types.SetValueFrom(ctx, types.StringType, []string{client.SpotEventInterruptionRisk, client.SpotEventInterrupted})
	plan.Enabled = types.BoolValue(false)
	upd := spotEventRuleUpdate(ctx, plan, state, &diags)
	if upd.Events == nil || len(*upd.Events) != 2 || (*upd.Events)[0] != client.SpotEventInterrupted || upd.Enabled == nil || *upd.Enabled || upd.Name != nil {
		t.Fatalf("got %+v", upd)
	}
}

func TestSpotEventRuleSchemaIsValid(t *testing.T) {
	var resp resource.SchemaResponse
	NewSpotEventRuleResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
		t.Fatal(d)
	}
}

func TestVPSSpotStateMapping(t *testing.T) {
	if got := spotObject(nil); !got.IsNull() {
		t.Fatalf("a VPS that is not spot has a null spot block: %v", got)
	}

	calm := spotObject(&client.VPSSpot{InterruptionRisk: "normal"})
	attrs := calm.Attributes()
	if calm.IsNull() || !attrs["interruption"].IsNull() || attrs["interruption_risk"].(types.String).ValueString() != "normal" {
		t.Fatalf("got %v", calm)
	}

	noticed := spotObject(&client.VPSSpot{
		InterruptionRisk: "elevated",
		Interruption: &client.VPSSpotInterruption{
			ID: "i1", Action: "delete", NoticeAt: "2026-12-10T10:00:00Z", ActionAt: "2026-12-10T10:02:00Z", HardStopAt: "2026-12-10T10:02:30Z",
		},
	})
	in := noticed.Attributes()["interruption"].(types.Object).Attributes()
	if in["action_at"].(types.String).ValueString() != "2026-12-10T10:02:00Z" || in["id"].(types.String).ValueString() != "i1" {
		t.Fatalf("got %v", noticed)
	}
}

func TestVPSStateFromAPIFillsSpot(t *testing.T) {
	ctx := context.Background()
	r := &vpsResource{}
	var diags diag.Diagnostics
	var state vpsResourceModel
	state.Spot = types.ObjectUnknown(vpsSpotAttrTypes)
	r.updateStateFromVPS(ctx, &state, &client.VPS{ID: 7, Plan: client.VPSPlan{PlanName: "gp.small.spot", Spot: true}, Spot: &client.VPSSpot{InterruptionRisk: "normal"}}, false, &diags)
	if state.Spot.IsUnknown() || state.Spot.IsNull() {
		t.Fatalf("a spot VPS must leave spot known after apply: %v", state.Spot)
	}
	var plain vpsResourceModel
	plain.Spot = types.ObjectUnknown(vpsSpotAttrTypes)
	r.updateStateFromVPS(ctx, &plain, &client.VPS{ID: 8}, false, &diags)
	if plain.Spot.IsUnknown() || !plain.Spot.IsNull() {
		t.Fatalf("a VPS that is not spot must leave spot null: %v", plain.Spot)
	}
	var _ attr.Value = plain.Spot
}

func TestVPSSchemaHasSpotBlock(t *testing.T) {
	var resp resource.SchemaResponse
	NewVPSResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	a, ok := resp.Schema.Attributes["spot"]
	if !ok || !a.IsComputed() || a.IsOptional() || a.IsRequired() {
		t.Fatalf("spot must be computed only: %v", a)
	}
	if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
		t.Fatal(d)
	}
}
