package provider

import (
	"context"
	"net/url"
	"sort"
	"strings"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &alertChannelResource{}
	_ resource.ResourceWithConfigure      = &alertChannelResource{}
	_ resource.ResourceWithImportState    = &alertChannelResource{}
	_ resource.ResourceWithValidateConfig = &alertChannelResource{}
	_ resource.Resource                   = &alertRuleResource{}
	_ resource.ResourceWithConfigure      = &alertRuleResource{}
	_ resource.ResourceWithValidateConfig = &alertRuleResource{}
	_ resource.ResourceWithImportState    = &alertRuleResource{}
)

// ---- cubepath_alert_channel ----

func NewAlertChannelResource() resource.Resource {
	return &alertChannelResource{}
}

type alertChannelResource struct {
	client *client.Client
}

type alertChannelModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Type          types.String `tfsdk:"type"`
	WebhookURL    types.String `tfsdk:"webhook_url"`
	RoutingKey    types.String `tfsdk:"routing_key"`
	BotToken      types.String `tfsdk:"bot_token"`
	AuthToken     types.String `tfsdk:"auth_token"`
	ChatID        types.String `tfsdk:"chat_id"`
	Region        types.String `tfsdk:"region"`
	Severity      types.String `tfsdk:"severity"`
	Lang          types.String `tfsdk:"lang"`
	SigningSecret types.String `tfsdk:"signing_secret"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	Email         types.String `tfsdk:"email"`
}

// alertChannelFields lists the attributes that travel in the API's config, in a stable order.
// Secret ones come back masked from the API and are kept from the configuration.
var alertChannelFields = []struct {
	name   string
	secret bool
	// apiDefault is what the API stores when the field is left out; reading it back must not
	// show a difference with an unset attribute.
	apiDefault string
}{
	{name: "webhook_url", secret: true},
	{name: "routing_key", secret: true},
	{name: "bot_token", secret: true},
	{name: "auth_token", secret: true},
	{name: "chat_id"},
	{name: "region", apiDefault: "us"},
	{name: "severity", apiDefault: "auto"},
	{name: "lang"},
}

// alertChannelTypeSpec says which config attributes a channel type takes: the required ones and the optional ones.
type alertChannelTypeSpec struct {
	required []string
	optional []string
}

// alertChannelTypes mirrors the channel type registry of the API (GET /triggers/notificators/types).
// The API validates the values; the provider only checks which attributes make sense for the type.
var alertChannelTypes = map[string]alertChannelTypeSpec{
	"email":          {},
	"slack":          {required: []string{"webhook_url"}},
	"discord":        {required: []string{"webhook_url"}},
	"pagerduty":      {required: []string{"routing_key"}, optional: []string{"region", "severity", "lang"}},
	"squadcast":      {required: []string{"webhook_url"}, optional: []string{"severity", "lang"}},
	"signed_webhook": {required: []string{"webhook_url"}, optional: []string{"auth_token", "severity", "lang"}},
	"teams":          {required: []string{"webhook_url"}, optional: []string{"lang"}},
	"telegram":       {required: []string{"bot_token", "chat_id"}, optional: []string{"lang"}},
}

func alertChannelTypeIDs() []string {
	ids := make([]string, 0, len(alertChannelTypes))
	for id := range alertChannelTypes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// field returns the model attribute behind a config key.
func (m *alertChannelModel) field(name string) *types.String {
	switch name {
	case "webhook_url":
		return &m.WebhookURL
	case "routing_key":
		return &m.RoutingKey
	case "bot_token":
		return &m.BotToken
	case "auth_token":
		return &m.AuthToken
	case "chat_id":
		return &m.ChatID
	case "region":
		return &m.Region
	case "severity":
		return &m.Severity
	case "lang":
		return &m.Lang
	}
	return nil
}

func (r *alertChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_channel"
}

func (r *alertChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Cloud Alerts notification channel: email (the account that creates it), Slack, " +
			"Discord, Microsoft Teams, Telegram, a signed webhook, or an on-call service (PagerDuty, Squadcast). " +
			"Alert rules send their notifications to channels. Each type takes its own " +
			"attributes: webhook_url (slack, discord, squadcast, signed_webhook, teams), " +
			"routing_key (pagerduty), bot_token and chat_id (telegram). The API never returns a secret after it is " +
			"set, only a masked tail, so the provider keeps the value from the configuration and shows a " +
			"difference when the masked tail changed outside Terraform. Import with the channel ID " +
			"(secrets import empty; the first apply sends them again)." + limitedTokenNote,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The ID of the channel.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description: "Name, unique in the organization: up to 64 letters, numbers, spaces and hyphens.",
				Required:    true,
			},
			"type": schema.StringAttribute{
				Description: "Channel type: email, slack, discord, teams, telegram, pagerduty, squadcast " +
					"or signed_webhook. Changing it forces a new channel.",
				Required:      true,
				Validators:    []validator.String{StringOneOf(alertChannelTypeIDs()...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"webhook_url": schema.StringAttribute{
				Description: "Incoming webhook URL, required for slack (https://hooks.slack.com/services/...), " +
					"discord (https://discord.com/api/webhooks/...), squadcast, signed_webhook and teams. " +
					"Must not be set for the other types.",
				Optional:  true,
				Sensitive: true,
			},
			"routing_key": schema.StringAttribute{
				Description: "PagerDuty Events API v2 integration (routing) key: 32 letters and numbers. " +
					"Required for pagerduty; must not be set for the other types.",
				Optional:  true,
				Sensitive: true,
			},
			"bot_token": schema.StringAttribute{
				Description: "Telegram bot token (123456:ABC...). Required for telegram; must not be set for the other types.",
				Optional:    true,
				Sensitive:   true,
			},
			"auth_token": schema.StringAttribute{
				Description: "Optional token sent as a Bearer Authorization header to a signed_webhook URL. " +
					"Must not be set for the other types.",
				Optional:  true,
				Sensitive: true,
			},
			"chat_id": schema.StringAttribute{
				Description: "Telegram chat: a number (-1001234567890) or @channelname. Required for telegram; " +
					"must not be set for the other types.",
				Optional: true,
			},
			"region": schema.StringAttribute{
				Description: "PagerDuty service region: us (default) or eu. Only for pagerduty.",
				Optional:    true,
				Validators:  []validator.String{StringOneOf("us", "eu")},
			},
			"severity": schema.StringAttribute{
				Description: "Severity the channel sends: auto (default, the severity of the alert rule), critical, " +
					"error, warning or info. For pagerduty, squadcast and signed_webhook.",
				Optional:   true,
				Validators: []validator.String{StringOneOf("auto", "critical", "error", "warning", "info")},
			},
			"lang": schema.StringAttribute{
				Description: "Language of the messages: en or es. Not for email, slack and discord.",
				Optional:    true,
				Validators:  []validator.String{StringOneOf("en", "es")},
			},
			"signing_secret": schema.StringAttribute{
				Description: "Signing secret (whsec_...) of a signed_webhook channel, used to verify the " +
					"Standard Webhooks signature of each delivery. The API creates it and shows it once, when the " +
					"channel is created: it stays in the state and is empty for an imported channel.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the channel is enabled. Defaults to true.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"email": schema.StringAttribute{
				Description:   "For email channels, the address notifications go to (the creator's account email).",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *alertChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

func (r *alertChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg alertChannelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Type.IsUnknown() || cfg.Type.IsNull() {
		return
	}
	channelType := cfg.Type.ValueString()
	spec, ok := alertChannelTypes[channelType]
	if !ok {
		return // StringOneOf reports it
	}
	wanted := map[string]bool{}
	for _, name := range spec.required {
		wanted[name] = true
	}
	for _, name := range spec.optional {
		wanted[name] = true
	}
	for _, f := range alertChannelFields {
		value := cfg.field(f.name)
		if !wanted[f.name] && !value.IsNull() && !value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(f.name), f.name+" not allowed",
				"Channels of type "+channelType+" do not take "+f.name+"; remove it.")
		}
	}
	for _, name := range spec.required {
		if cfg.field(name).IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Missing "+name,
				"Channels of type "+channelType+" need "+name+".")
		}
	}
}

// channelConfig is the config the API receives for a new channel: every attribute that is set.
func channelConfig(plan *alertChannelModel) map[string]string {
	cfg := map[string]string{}
	for _, f := range alertChannelFields {
		if v := knownString(*plan.field(f.name)); v != nil {
			cfg[f.name] = *v
		}
	}
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

// channelConfigChanges is the config of an update: the attributes that changed. One that was
// removed goes as an empty text, which clears it (the API puts a default back where there is one).
func channelConfigChanges(plan, state *alertChannelModel) map[string]string {
	cfg := map[string]string{}
	for _, f := range alertChannelFields {
		p, s := *plan.field(f.name), *state.field(f.name)
		if p.Equal(s) || p.IsUnknown() {
			continue
		}
		if p.IsNull() {
			cfg[f.name] = ""
		} else {
			cfg[f.name] = p.ValueString()
		}
	}
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

func (r *alertChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan alertChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	enabled := plan.Enabled.ValueBool()
	createReq := &client.CreateAlertChannelRequest{
		Name:    plan.Name.ValueString(),
		Type:    plan.Type.ValueString(),
		Config:  channelConfig(&plan),
		Enabled: &enabled,
	}

	ch, err := r.client.Alerts.CreateChannel(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError("Error creating alert channel", err.Error())
		return
	}
	mapAlertChannel(&plan, ch, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *alertChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state alertChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ch, err := r.client.Alerts.GetChannel(ctx, state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_alerts") {
			return
		}
		resp.Diagnostics.AddError("Error reading alert channel", err.Error())
		return
	}
	mapAlertChannel(&state, ch, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *alertChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state alertChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := &client.UpdateAlertChannelRequest{Config: channelConfigChanges(&plan, &state)}
	if !plan.Name.Equal(state.Name) {
		updateReq.Name = knownString(plan.Name)
	}
	if !plan.Enabled.Equal(state.Enabled) {
		updateReq.Enabled = knownBool(plan.Enabled)
	}

	ch, err := r.client.Alerts.UpdateChannel(ctx, state.ID.ValueString(), updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error updating alert channel", err.Error())
		return
	}
	mapAlertChannel(&plan, ch, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *alertChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state alertChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteGone(r.client, r.client.Alerts.DeleteChannel(ctx, state.ID.ValueString()), "cubepath_alerts"); err != nil {
		resp.Diagnostics.AddError("Error deleting alert channel", err.Error())
	}
}

func (r *alertChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// maskAlertSecret gives the masked form the API shows for a stored secret: a URL keeps scheme and host and
// the last 4 characters (https://host/***abcd); any other secret is **** plus the last 4 characters from 16
// characters up, and ******** below.
func maskAlertSecret(name, value string) string {
	runes := []rune(value)
	if name == "webhook_url" {
		u, err := url.Parse(value)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "***"
		}
		tail := ""
		if len(runes) > 4 {
			tail = string(runes[len(runes)-4:])
		}
		return u.Scheme + "://" + u.Host + "/***" + tail
	}
	if len(runes) >= 16 {
		return "****" + string(runes[len(runes)-4:])
	}
	return "********"
}

// mapAlertChannel copies the API view into state. Secrets come back masked, so the value of the
// configuration stays in state. On a read (detectDrift) a secret whose masked form is not the one the
// API shows was changed outside Terraform: the state takes the masked text, which makes the next plan
// send the configured value again. The public attributes come from the API, except when the API shows
// the value it uses for an attribute that was left out.
func mapAlertChannel(state *alertChannelModel, ch *client.AlertChannel, detectDrift bool) {
	state.ID = types.StringValue(ch.ID)
	state.Name = types.StringValue(ch.Name)
	state.Type = types.StringValue(ch.Type)
	state.Enabled = types.BoolValue(ch.Enabled)
	if email, ok := ch.Config["email"]; ok && email != "" {
		state.Email = types.StringValue(email)
	} else {
		state.Email = types.StringNull()
	}

	for _, f := range alertChannelFields {
		attr := state.field(f.name)
		shown, present := ch.Config[f.name]
		if f.secret {
			switch {
			case attr.IsNull() || attr.IsUnknown():
				*attr = types.StringNull()
			case detectDrift && !present:
				*attr = types.StringNull()
			case detectDrift && shown != maskAlertSecret(f.name, strings.TrimSpace(attr.ValueString())):
				*attr = types.StringValue(shown)
			}
			continue
		}
		switch {
		case !present || shown == "":
			*attr = types.StringNull()
		case (attr.IsNull() || attr.IsUnknown()) && shown == f.apiDefault:
			*attr = types.StringNull()
		default:
			*attr = types.StringValue(shown)
		}
	}

	// The signing secret is shown once, in the response that creates the channel.
	switch {
	case ch.SigningSecret != nil && *ch.SigningSecret != "":
		state.SigningSecret = types.StringValue(*ch.SigningSecret)
	case state.SigningSecret.IsUnknown():
		state.SigningSecret = types.StringNull()
	}
}

// ---- cubepath_alert_rule ----

func NewAlertRuleResource() resource.Resource {
	return &alertRuleResource{}
}

type alertRuleResource struct {
	client *client.Client
}

type alertRuleModel struct {
	ID              types.String  `tfsdk:"id"`
	ProjectID       types.Int64   `tfsdk:"project_id"`
	Name            types.String  `tfsdk:"name"`
	Description     types.String  `tfsdk:"description"`
	TargetType      types.String  `tfsdk:"target_type"`
	TargetID        types.String  `tfsdk:"target_id"`
	TargetName      types.String  `tfsdk:"target_name"`
	MetricType      types.String  `tfsdk:"metric_type"`
	RuleKind        types.String  `tfsdk:"rule_kind"`
	Operator        types.String  `tfsdk:"operator"`
	Threshold       types.Float64 `tfsdk:"threshold"`
	DurationSeconds types.Int64   `tfsdk:"duration_seconds"`
	CooldownSeconds types.Int64   `tfsdk:"cooldown_seconds"`
	ChannelIDs      types.Set     `tfsdk:"channel_ids"`
	Enabled         types.Bool    `tfsdk:"enabled"`
	Status          types.String  `tfsdk:"status"`
}

func (r *alertRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_rule"
}

func (r *alertRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Cloud Alerts rule: notifies the given channels when a signal of a resource crosses " +
			"a threshold for a sustained time, or when the resource gets into a bad state. What can be watched, " +
			"with the unit and range of each signal, is listed by the alert catalog of the API " +
			"(GET /triggers/catalog, or `cubecli alert catalog`). The API checks the target, the signal and the " +
			"condition when the rule is applied. Import with the rule ID. A token limited to projects cannot list the " +
			"notification channels of the organization, so `channel_ids` must be known beforehand: create the channels " +
			"with a token that is not limited (cubepath_alert_channel) and pass their IDs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The ID of the rule.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.Int64Attribute{
				Description:   "Project ID. Changing it forces a new rule.",
				Required:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "Name, unique in the organization: up to 128 letters, numbers, spaces and hyphens.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Description, up to 500 characters.",
				Optional:    true,
			},
			"target_type": schema.StringAttribute{
				Description: "Kind of resource the rule watches, as listed in the alert catalog (for example vps, " +
					"baremetal, availability_group, object_storage_bucket, organization, managed_database, " +
					"kubernetes_cluster, load_balancer, nat_gateway or cdn_zone).",
				Required: true,
			},
			"target_id": schema.StringAttribute{
				Description: "ID of the watched resource, of the kind the catalog gives for the target type: the VPS " +
					"id, or the uuid of the other resources (for a baremetal server, the id attribute of " +
					"cubepath_baremetal), or the organization ID for organization rules. A bucket rule must be " +
					"created in the bucket's project.",
				Required: true,
			},
			"target_name": schema.StringAttribute{
				Description: "Name of the watched resource, when it has one (bucket, managed database, Kubernetes " +
					"cluster, load balancer, NAT gateway or CDN zone), null for other targets.",
				Computed: true,
			},
			"metric_type": schema.StringAttribute{
				Description: "Signal to watch, a key of the alert catalog for the target type (for example cpu, ram, " +
					"disk, network_in, network_out, storage_size_gb or node_memory_pressure).",
				Required: true,
			},
			"rule_kind": schema.StringAttribute{
				Description: "threshold (the rule fires when the signal crosses the threshold) or state (it fires " +
					"when the resource is in a bad state; operator and threshold are fixed by the signal).",
				Computed:      true,
				PlanModifiers: []planmodifier.String{keepWhileSignalUnchanged{}},
			},
			"operator": schema.StringAttribute{
				Description: "Comparison: gt, gte, lt, lte or eq, as the signal allows (monthly signals only accept " +
					"gt and gte). Required for a threshold signal; leave it out for a state signal. When " +
					"omitted, the value the API keeps for the rule is used.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{keepWhileSignalUnchanged{}},
			},
			"threshold": schema.Float64Attribute{
				Description: "Threshold, in the unit of the signal and within its range (see the alert catalog). " +
					"Required for a threshold signal; leave it out for a state signal.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Float64{keepWhileSignalUnchangedFloat{}},
			},
			"duration_seconds": schema.Int64Attribute{
				Description: "How long the condition must hold before the rule fires, 60 to 3600. Defaults to 300. " +
					"Ignored by monthly metrics, which fire once per month as soon as the threshold is crossed and " +
					"reset on the 1st (UTC): leave it unset for them.",
				Optional:   true,
				Computed:   true,
				Default:    int64default.StaticInt64(300),
				Validators: []validator.Int64{Int64Between(60, 3600)},
			},
			"cooldown_seconds": schema.Int64Attribute{
				Description: "Minimum time between two notifications, 60 to 86400. Defaults to 600. Ignored by " +
					"monthly metrics.",
				Optional:   true,
				Computed:   true,
				Default:    int64default.StaticInt64(600),
				Validators: []validator.Int64{Int64Between(60, 86400)},
			},
			"channel_ids": schema.SetAttribute{
				Description: "IDs of the channels to notify (cubepath_alert_channel), 1 to 10.",
				Required:    true,
				ElementType: types.StringType,
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the rule is evaluated. Defaults to true.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"status": schema.StringAttribute{
				Description: "Current status: enabled, disabled, triggered or resolved.",
				Computed:    true,
			},
		},
	}
}

func (r *alertRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

// alertActions builds one notify action per channel, in a stable order.
func alertActions(channelIDs []string) []client.AlertRuleAction {
	ids := append([]string(nil), channelIDs...)
	sort.Strings(ids)
	actions := make([]client.AlertRuleAction, 0, len(ids))
	for i, id := range ids {
		actions = append(actions, client.AlertRuleAction{ActionType: "notify", NotificatorID: id, Order: i, Enabled: true})
	}
	return actions
}

func (r *alertRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan alertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	channels := stringsFromSet(ctx, plan.ChannelIDs, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	rule, err := r.client.Alerts.CreateRule(ctx, &client.CreateAlertRuleRequest{
		ProjectID:       int(plan.ProjectID.ValueInt64()),
		Name:            plan.Name.ValueString(),
		Description:     knownString(plan.Description),
		TargetType:      plan.TargetType.ValueString(),
		TargetID:        plan.TargetID.ValueString(),
		MetricType:      plan.MetricType.ValueString(),
		Operator:        plan.Operator.ValueString(),
		Threshold:       knownFloat(plan.Threshold),
		DurationSeconds: int(plan.DurationSeconds.ValueInt64()),
		CooldownSeconds: int(plan.CooldownSeconds.ValueInt64()),
		Actions:         alertActions(channels),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating alert rule", err.Error())
		return
	}

	if !plan.Enabled.ValueBool() {
		status := "disabled"
		rule, err = r.client.Alerts.UpdateRule(ctx, rule.ID, &client.UpdateAlertRuleRequest{Status: &status})
		if err != nil {
			resp.Diagnostics.AddError("Error disabling alert rule", err.Error())
			return
		}
	}

	mapAlertRule(ctx, &plan, rule, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *alertRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state alertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	rule, err := r.client.Alerts.GetRule(ctx, state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_alerts") {
			return
		}
		resp.Diagnostics.AddError("Error reading alert rule", err.Error())
		return
	}
	mapAlertRule(ctx, &state, rule, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *alertRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state alertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := &client.UpdateAlertRuleRequest{
		Name:            knownString(plan.Name),
		TargetType:      knownString(plan.TargetType),
		TargetID:        knownString(plan.TargetID),
		MetricType:      knownString(plan.MetricType),
		Operator:        knownString(plan.Operator),
		Threshold:       knownFloat(plan.Threshold),
		DurationSeconds: knownInt(plan.DurationSeconds),
		CooldownSeconds: knownInt(plan.CooldownSeconds),
	}
	if !plan.Description.Equal(state.Description) {
		description := plan.Description.ValueString() // null clears it
		updateReq.Description = &description
	}
	if !plan.ChannelIDs.Equal(state.ChannelIDs) {
		channels := stringsFromSet(ctx, plan.ChannelIDs, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		updateReq.Actions = alertActions(channels)
	}
	if !plan.Enabled.Equal(state.Enabled) {
		status := "disabled"
		if plan.Enabled.ValueBool() {
			status = "enabled"
		}
		updateReq.Status = &status
	}

	rule, err := r.client.Alerts.UpdateRule(ctx, state.ID.ValueString(), updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error updating alert rule", err.Error())
		return
	}
	mapAlertRule(ctx, &plan, rule, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *alertRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state alertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteGone(r.client, r.client.Alerts.DeleteRule(ctx, state.ID.ValueString()), "cubepath_alerts"); err != nil {
		resp.Diagnostics.AddError("Error deleting alert rule", err.Error())
	}
}

func (r *alertRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// mapAlertRule copies the API view of a rule into state.
func mapAlertRule(ctx context.Context, state *alertRuleModel, rule *client.AlertRule, diags *diag.Diagnostics) {
	channels := []string{}
	for _, a := range rule.Actions {
		if a.ActionType == "notify" && a.NotificatorID != "" {
			channels = append(channels, a.NotificatorID)
		}
	}
	set, d := types.SetValueFrom(ctx, types.StringType, channels)
	diags.Append(d...)
	state.ChannelIDs = set
	fillAlertRule(state, rule)
}

func fillAlertRule(state *alertRuleModel, rule *client.AlertRule) {
	state.ID = types.StringValue(rule.ID)
	state.ProjectID = types.Int64Value(int64(rule.ProjectID))
	state.Name = types.StringValue(rule.Name)
	state.Description = stringOrNull(rule.Description)
	state.TargetType = types.StringValue(rule.TargetType)
	state.TargetID = sameOrAPI(state.TargetID, rule.TargetID)
	state.TargetName = stringOrNull(rule.TargetName)
	state.MetricType = types.StringValue(rule.MetricType)
	state.RuleKind = types.StringValue(rule.RuleKind)
	state.Operator = types.StringValue(rule.Operator)
	state.Threshold = types.Float64Value(rule.Threshold)
	state.DurationSeconds = types.Int64Value(int64(rule.DurationSeconds))
	state.CooldownSeconds = types.Int64Value(int64(rule.CooldownSeconds))
	state.Status = types.StringValue(rule.Status)
	state.Enabled = types.BoolValue(rule.Status != "disabled")
}

// ValidateConfig requires the uuid when the target is a baremetal server.
func (r *alertRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateBaremetalTarget(ctx, req.Config, "target_type", "target_id", &resp.Diagnostics)
}

// keepWhileSignalUnchanged plans the operator the API keeps for a rule when it is not configured and the rule
// still watches the same signal of the same resource kind (a state rule has a fixed condition the API chose,
// and it would otherwise show "known after apply" on every update). If the signal changes the value is left
// unknown: the API decides it, or asks for it.
type keepWhileSignalUnchanged struct{}

func (keepWhileSignalUnchanged) Description(_ context.Context) string {
	return "Keeps the current value when it is not configured and the watched signal does not change."
}

func (m keepWhileSignalUnchanged) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (keepWhileSignalUnchanged) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if signalUnchanged(ctx, req.Plan, req.State, req.ConfigValue.IsNull(), req.State.Raw.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

// keepWhileSignalUnchangedFloat is keepWhileSignalUnchanged for the threshold.
type keepWhileSignalUnchangedFloat struct{}

func (keepWhileSignalUnchangedFloat) Description(_ context.Context) string {
	return "Keeps the current value when it is not configured and the watched signal does not change."
}

func (m keepWhileSignalUnchangedFloat) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (keepWhileSignalUnchangedFloat) PlanModifyFloat64(ctx context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response) {
	if signalUnchanged(ctx, req.Plan, req.State, req.ConfigValue.IsNull(), req.State.Raw.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func signalUnchanged(ctx context.Context, plan tfsdk.Plan, state tfsdk.State, notConfigured, noState bool) bool {
	if noState || !notConfigured {
		return false
	}
	for _, attr := range []string{"target_type", "metric_type"} {
		var planned, current types.String
		if plan.GetAttribute(ctx, path.Root(attr), &planned).HasError() || state.GetAttribute(ctx, path.Root(attr), &current).HasError() {
			return false
		}
		if planned.IsUnknown() || !planned.Equal(current) {
			return false
		}
	}
	return true
}
