package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &spotEventRuleResource{}
	_ resource.ResourceWithConfigure      = &spotEventRuleResource{}
	_ resource.ResourceWithImportState    = &spotEventRuleResource{}
	_ resource.ResourceWithValidateConfig = &spotEventRuleResource{}
)

var spotEventTypes = map[string]bool{
	client.SpotEventInterruptionNotice:    true,
	client.SpotEventInterrupted:           true,
	client.SpotEventInterruptionRisk:      true,
	client.SpotEventInterruptionCancelled: true,
}

func NewSpotEventRuleResource() resource.Resource {
	return &spotEventRuleResource{}
}

type spotEventRuleResource struct {
	client *client.Client
}

type spotEventRuleModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	DestinationUUID types.String `tfsdk:"destination_uuid"`
	Events          types.Set    `tfsdk:"events"`
	ProjectID       types.Int64  `tfsdk:"project_id"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	CreatedAt       types.String `tfsdk:"created_at"`
}

func (r *spotEventRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_spot_event_rule"
}

func (r *spotEventRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Sends the spot events (interruption notice, interrupted, interruption risk and interruption " +
			"cancelled) of the spot instances of the organization, or of one project, to a " +
			"cubepath_object_storage_event_destination. The destination is the same one used for Object Storage " +
			"events. Import with the rule UUID." + limitedTokenNote,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The UUID of the rule.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description: "Rule name: 1 to 64 letters, digits, hyphens and spaces, with no hyphen at either end and no two hyphens in a row.",
				Required:    true,
			},
			"destination_uuid": schema.StringAttribute{
				Description: "UUID of the event destination. It must be enabled. Changing it forces a new rule.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"events": schema.SetAttribute{
				Description: "Event types: vps.spot.interruption_notice, vps.spot.interrupted, " +
					"vps.spot.interruption_risk and/or vps.spot.interruption_cancelled (1 to 4).",
				ElementType: types.StringType,
				Required:    true,
			},
			"project_id": schema.Int64Attribute{
				Description: "Only the spot instances of this project. Omit it to cover the whole organization. " +
					"Changing it forces a new rule.",
				Optional: true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.RequiresReplace(),
				},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the rule sends events. Defaults to true.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"created_at": schema.StringAttribute{
				Description:   "When the rule was created.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *spotEventRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *spotEventRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if !name.IsNull() && !name.IsUnknown() {
		resp.Diagnostics.Append(validateSpotRuleName(name.ValueString())...)
	}
	var events types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("events"), &events)...)
	if resp.Diagnostics.HasError() || events.IsNull() || events.IsUnknown() {
		return
	}
	for _, e := range events.Elements() {
		if e.IsUnknown() {
			return
		}
	}
	resp.Diagnostics.Append(validateSpotEvents(stringsFromSet(ctx, events, &resp.Diagnostics))...)
}

var spotRuleNameChars = regexp.MustCompile(`^[a-zA-Z0-9\- ]+$`)

// validateSpotRuleName applies the rules of the API: 1 to 64 letters, digits, hyphens and
// spaces, no hyphen at either end and no two hyphens in a row (surrounding spaces are trimmed).
func validateSpotRuleName(value string) diag.Diagnostics {
	var diags diag.Diagnostics
	v := strings.Trim(value, " ")
	var problem string
	switch {
	case v == "":
		problem = "The name cannot be empty."
	case len(v) > 64:
		problem = "The name cannot exceed 64 characters."
	case !spotRuleNameChars.MatchString(v):
		problem = "The name can only have letters, digits, hyphens and spaces."
	case strings.HasPrefix(v, "-") || strings.HasSuffix(v, "-"):
		problem = "The name cannot start or end with a hyphen."
	case strings.Contains(v, "--"):
		problem = "The name cannot contain consecutive hyphens."
	}
	if problem != "" {
		diags.AddAttributeError(path.Root("name"), "Invalid name", problem)
	}
	return diags
}

func validateSpotEvents(values []string) diag.Diagnostics {
	var diags diag.Diagnostics
	if len(values) == 0 {
		diags.AddAttributeError(path.Root("events"), "Invalid events", "Choose at least one event type.")
	}
	for _, v := range values {
		if !spotEventTypes[v] {
			diags.AddAttributeError(path.Root("events"), "Invalid events",
				fmt.Sprintf("Unknown event type %q: use vps.spot.interruption_notice, vps.spot.interrupted, "+
					"vps.spot.interruption_risk or vps.spot.interruption_cancelled.", v))
		}
	}
	return diags
}

func (r *spotEventRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan spotEventRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	events := stringsFromSet(ctx, plan.Events, &resp.Diagnostics)
	sort.Strings(events)

	created, err := r.client.Spot.CreateEventRule(ctx, &client.CreateSpotEventRuleRequest{
		Name:            plan.Name.ValueString(),
		DestinationUUID: plan.DestinationUUID.ValueString(),
		Events:          events,
		ProjectID:       knownInt(plan.ProjectID),
		Enabled:         plan.Enabled.ValueBool(),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating spot event rule", err.Error())
		return
	}
	resp.Diagnostics.Append(mapSpotEventRule(ctx, &plan, created)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *spotEventRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state spotEventRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.Spot.GetEventRule(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading spot event rule", err.Error())
		return
	}
	if rule == nil {
		readMissing(ctx, r.client, &resp.State, &resp.Diagnostics, "cubepath_spot_event_rule")
		return
	}
	resp.Diagnostics.Append(mapSpotEventRule(ctx, &state, rule)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *spotEventRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state spotEventRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	upd := spotEventRuleUpdate(ctx, plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.client.Spot.UpdateEventRule(ctx, state.ID.ValueString(), upd)
	if err != nil {
		resp.Diagnostics.AddError("Error updating spot event rule", err.Error())
		return
	}
	plan.ID = state.ID
	resp.Diagnostics.Append(mapSpotEventRule(ctx, &plan, updated)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// spotEventRuleUpdate sends only what changed between the state and the plan.
func spotEventRuleUpdate(ctx context.Context, plan, state spotEventRuleModel, diags *diag.Diagnostics) *client.UpdateSpotEventRuleRequest {
	upd := &client.UpdateSpotEventRuleRequest{}
	if !plan.Name.Equal(state.Name) {
		upd.Name = knownString(plan.Name)
	}
	if !plan.Events.Equal(state.Events) {
		events := stringsFromSet(ctx, plan.Events, diags)
		sort.Strings(events)
		upd.Events = &events
	}
	if !plan.Enabled.Equal(state.Enabled) {
		upd.Enabled = knownBool(plan.Enabled)
	}
	return upd
}

func (r *spotEventRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state spotEventRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteGone(r.client, r.client.Spot.DeleteEventRule(ctx, state.ID.ValueString()), "cubepath_spot_event_rule"); err != nil {
		resp.Diagnostics.AddError("Error deleting spot event rule", err.Error())
	}
}

func (r *spotEventRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	rule, err := r.client.Spot.GetEventRule(ctx, req.ID)
	if err == nil && rule == nil {
		err = fmt.Errorf("spot event rule %s not found", req.ID)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error importing spot event rule", err.Error())
		return
	}
	state := spotEventRuleModel{}
	resp.Diagnostics.Append(mapSpotEventRule(ctx, &state, rule)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func mapSpotEventRule(ctx context.Context, m *spotEventRuleModel, rule *client.SpotEventRule) diag.Diagnostics {
	m.ID = types.StringValue(rule.UUID)
	m.Name = types.StringValue(rule.Name)
	m.DestinationUUID = types.StringValue(rule.DestinationUUID)
	events, diags := types.SetValueFrom(ctx, types.StringType, rule.Events)
	m.Events = events
	if rule.ProjectID != nil {
		m.ProjectID = types.Int64Value(int64(*rule.ProjectID))
	} else {
		m.ProjectID = types.Int64Null()
	}
	m.Enabled = types.BoolValue(rule.Enabled)
	m.CreatedAt = stringOrNull(rule.CreatedAt)
	return diags
}
