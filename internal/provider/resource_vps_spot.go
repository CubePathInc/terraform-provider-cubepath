package provider

import (
	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var vpsSpotInterruptionAttrTypes = map[string]attr.Type{
	"id":           types.StringType,
	"action":       types.StringType,
	"notice_at":    types.StringType,
	"action_at":    types.StringType,
	"hard_stop_at": types.StringType,
}

var vpsSpotAttrTypes = map[string]attr.Type{
	"interruption":      types.ObjectType{AttrTypes: vpsSpotInterruptionAttrTypes},
	"interruption_risk": types.StringType,
}

// vpsSpotAttribute is the read only spot block of cubepath_vps. It is null unless the plan is a spot plan.
func vpsSpotAttribute() schema.Attribute {
	return schema.SingleNestedAttribute{
		Description: "Spot state of the VPS (read-only). Null unless plan_name is a spot plan. A spot VPS is cheaper " +
			"and CubePath can interrupt it: it is deleted after a notice, and the next apply creates it again.",
		Computed: true,
		Attributes: map[string]schema.Attribute{
			"interruption": schema.SingleNestedAttribute{
				Description: "The interruption notice. Null while there is none.",
				Computed:    true,
				Attributes: map[string]schema.Attribute{
					"id":           schema.StringAttribute{Description: "ID of the interruption.", Computed: true},
					"action":       schema.StringAttribute{Description: "What happens at action_at: delete.", Computed: true},
					"notice_at":    schema.StringAttribute{Description: "When the notice was sent (RFC 3339, UTC).", Computed: true},
					"action_at":    schema.StringAttribute{Description: "When the VPS is deleted (RFC 3339, UTC).", Computed: true},
					"hard_stop_at": schema.StringAttribute{Description: "Latest moment the VPS is stopped (RFC 3339, UTC).", Computed: true},
				},
			},
			"interruption_risk": schema.StringAttribute{
				Description: "normal, or elevated when the host is under pressure and an interruption is more likely.",
				Computed:    true,
			},
		},
	}
}

// spotObject maps the spot block of the API to the state: null for a VPS that is not spot.
func spotObject(spot *client.VPSSpot) types.Object {
	if spot == nil {
		return types.ObjectNull(vpsSpotAttrTypes)
	}
	interruption := types.ObjectNull(vpsSpotInterruptionAttrTypes)
	if n := spot.Interruption; n != nil {
		interruption = types.ObjectValueMust(vpsSpotInterruptionAttrTypes, map[string]attr.Value{
			"id":           types.StringValue(n.ID),
			"action":       types.StringValue(n.Action),
			"notice_at":    types.StringValue(n.NoticeAt),
			"action_at":    types.StringValue(n.ActionAt),
			"hard_stop_at": types.StringValue(n.HardStopAt),
		})
	}
	return types.ObjectValueMust(vpsSpotAttrTypes, map[string]attr.Value{
		"interruption":      interruption,
		"interruption_risk": types.StringValue(spot.InterruptionRisk),
	})
}
