package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/cubepath/terraform-provider-cubepath/internal/utils"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var (
	_ resource.Resource                   = &streamLibraryResource{}
	_ resource.ResourceWithConfigure      = &streamLibraryResource{}
	_ resource.ResourceWithImportState    = &streamLibraryResource{}
	_ resource.ResourceWithValidateConfig = &streamLibraryResource{}
)

// The waits are variables so the tests can shorten them.
var (
	streamLibraryCreateTimeout = 15 * time.Minute
	streamLibraryDeleteTimeout = 30 * time.Minute
	streamLibraryPollInterval  = 5 * time.Second
)

// streamResolutions are the heights a library can encode (api/video: utils/video_resolutions.py).
var streamResolutions = []int64{240, 360, 480, 720, 1080, 1440, 2160}

// streamControlIDs are the controls of the player that can be switched on or off.
var streamControlIDs = []string{
	"play", "big_play", "volume", "time_current", "duration", "progress",
	"captions", "settings", "pip", "airplay", "cast", "fullscreen",
}

var streamColorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// streamDomainRe is a lower-case host: no scheme, port, path or wildcard.
var streamDomainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func NewStreamLibraryResource() resource.Resource {
	return &streamLibraryResource{}
}

type streamLibraryResource struct {
	client *client.Client
}

type streamLibraryResourceModel struct {
	ID             types.String `tfsdk:"id"`
	UUID           types.String `tfsdk:"uuid"`
	Name           types.String `tfsdk:"name"`
	Protection     types.String `tfsdk:"protection"`
	ProjectID      types.Int64  `tfsdk:"project_id"`
	Resolutions    types.Set    `tfsdk:"resolutions"`
	AllowedDomains types.Set    `tfsdk:"allowed_domains"`
	Player         types.Object `tfsdk:"player"`
	DRM            types.Object `tfsdk:"drm"`
	Status         types.String `tfsdk:"status"`
	DeliveryHost   types.String `tfsdk:"delivery_host"`
	EmbedBaseURL   types.String `tfsdk:"embed_base_url"`
	CreatedAt      types.String `tfsdk:"created_at"`
}

type streamDRMModel struct {
	Systems types.Set `tfsdk:"systems"`
}

var streamDRMAttrTypes = map[string]attr.Type{"systems": types.SetType{ElemType: types.StringType}}

var streamDRMSystems = []string{"widevine", "playready", "fairplay"}

type streamPlayerModel struct {
	Lang        types.String `tfsdk:"lang"`
	Color       types.String `tfsdk:"color"`
	Controls    types.Map    `tfsdk:"controls"`
	ControlsOff types.Bool   `tfsdk:"controls_off"`
	Rates       types.Set    `tfsdk:"rates"`
	Compact     types.Bool   `tfsdk:"compact"`
}

var streamPlayerAttrTypes = map[string]attr.Type{
	"lang":         types.StringType,
	"color":        types.StringType,
	"controls":     types.MapType{ElemType: types.BoolType},
	"controls_off": types.BoolType,
	"rates":        types.SetType{ElemType: types.NumberType},
	"compact":      types.BoolType,
}

func (r *streamLibraryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stream_library"
}

func (r *streamLibraryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a CubePath Stream video library: the container of the videos of a project, with its own " +
			"delivery domain, protection, encoding qualities, allowed embedding domains and player appearance. " +
			"Creating a library provisions its storage, access key and CDN zone, and Terraform waits until the library " +
			"is active. Videos are not Terraform resources (uploads are binary and transient): upload and manage them " +
			"with cubecli, the API or the MCP server. A library that still holds videos is deleted asynchronously: " +
			"the videos are purged first, and destroy waits for it. Import with the library UUID " +
			"(terraform import cubepath_stream_library.example <uuid>).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The UUID of the library.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"uuid": schema.StringAttribute{
				Description:   "The UUID of the library (same as id).",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description: "Library name, 1 to 100 characters without leading or trailing spaces, unique in the organization. " +
					"It can be changed in place.",
				Required: true,
			},
			"protection": schema.StringAttribute{
				Description: "How the videos are delivered: signed (the default; the playlists carry a short-lived token, so the " +
					"files cannot be shared by URL) or public. It can be changed in place.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("signed"),
			},
			"project_id": schema.Int64Attribute{
				Description: "Project ID of the library. Defaults to the organization's first project (a token limited to " +
					"projects must give it). Each project with Stream has its own storage, so libraries can live in " +
					"different projects. The API cannot move a library, so changing it forces a new library.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
					int64planmodifier.RequiresReplace(),
				},
			},
			"resolutions": schema.SetAttribute{
				Description: "Heights, in pixels, that new videos are encoded in: any of 240, 360, 480, 720, 1080, 1440, 2160. " +
					"All seven when omitted. Changing it affects the next encodings; videos already encoded are not touched.",
				ElementType:   types.Int64Type,
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"allowed_domains": schema.SetAttribute{
				Description: "Domains that may embed the player (lower-case hosts, no scheme, port, path or wildcard; at most 50). " +
					"An empty set lets any site embed. When omitted the list is not managed and keeps what the library has; " +
					"set it to [] to clear it.",
				ElementType:   types.StringType,
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"player": schema.SingleNestedAttribute{
				Description: "Appearance of the embedded player. Only what is set here is stored, the rest keeps the player's " +
					"defaults; removing the block resets everything to the defaults. The watermark and the logo are images " +
					"and are set with the API or cubecli.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"lang": schema.StringAttribute{
						Description: "Language of the player: auto, es or en.",
						Optional:    true,
					},
					"color": schema.StringAttribute{
						Description: "Accent color as lower-case #rrggbb.",
						Optional:    true,
					},
					"controls": schema.MapAttribute{
						Description: "Shows (true) or hides (false) a control, keyed by: " + strings.Join(streamControlIDs, ", ") + ".",
						ElementType: types.BoolType,
						Optional:    true,
					},
					"controls_off": schema.BoolAttribute{
						Description: "Hides all the controls.",
						Optional:    true,
					},
					"rates": schema.SetAttribute{
						Description: "Playback speeds offered: 1 to 12 numbers from 0.25 to 4 in steps of 0.05, including 1.",
						ElementType: types.NumberType,
						Optional:    true,
					},
					"compact": schema.BoolAttribute{
						Description: "Compact layout of the controls.",
						Optional:    true,
					},
				},
			},
			"drm": schema.SingleNestedAttribute{
				Description: "DRM (Widevine, PlayReady and FairPlay) for the videos encoded from now on; the block being present " +
					"turns it on and removing it turns it off. Videos already encoded are not touched. It needs the video_drm " +
					"permission of the organization (the API refuses it otherwise) and protection signed. Every license has a cost.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"systems": schema.SetAttribute{
						Description:   "DRM systems to package for: any of widevine, playready, fairplay. All three when omitted.",
						ElementType:   types.StringType,
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
					},
				},
			},
			"status": schema.StringAttribute{
				Description: "provisioning, active, failed or deleting.",
				Computed:    true,
			},
			"delivery_host": schema.StringAttribute{
				Description:   "Host that delivers the videos of the library (v-<id>.cubecdn.io).",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"embed_base_url": schema.StringAttribute{
				Description:   "Base URL of the embedded player; a video is embedded at <embed_base_url>/<video uuid>.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Description:   "Creation time (ISO 8601).",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *streamLibraryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ---------------------------------------------------------------------------
// Validation: the API answers 400 for these, and a value it would normalize
// (a capital letter, an untrimmed name) would make the result differ from the plan.
// ---------------------------------------------------------------------------

func (r *streamLibraryResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg streamLibraryResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !cfg.Name.IsNull() && !cfg.Name.IsUnknown() {
		name := cfg.Name.ValueString()
		if n := len([]rune(name)); n < 1 || n > 100 || strings.TrimSpace(name) != name || strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid library name",
				"The name must have 1 to 100 characters, no control characters and no leading or trailing spaces.")
		}
	}
	if !cfg.Protection.IsNull() && !cfg.Protection.IsUnknown() {
		if p := cfg.Protection.ValueString(); p != "signed" && p != "public" {
			resp.Diagnostics.AddAttributeError(path.Root("protection"), "Invalid protection",
				fmt.Sprintf("protection must be signed or public, got %q.", p))
		}
	}
	if !cfg.Resolutions.IsNull() && !cfg.Resolutions.IsUnknown() {
		got := int64Set(cfg.Resolutions)
		if len(got) == 0 {
			resp.Diagnostics.AddAttributeError(path.Root("resolutions"), "Invalid resolutions",
				"At least one resolution is needed; leave the attribute out for all of them.")
		}
		for _, h := range got {
			if !containsInt64(streamResolutions, h) {
				resp.Diagnostics.AddAttributeError(path.Root("resolutions"), "Invalid resolution",
					fmt.Sprintf("%d is not a resolution of CubePath Stream; use 240, 360, 480, 720, 1080, 1440 or 2160.", h))
			}
		}
	}
	if !cfg.AllowedDomains.IsNull() && !cfg.AllowedDomains.IsUnknown() {
		var domains []string
		for _, e := range cfg.AllowedDomains.Elements() {
			if s, ok := e.(types.String); ok && !s.IsUnknown() && !s.IsNull() {
				domains = append(domains, s.ValueString())
			}
		}
		if len(domains) > 50 {
			resp.Diagnostics.AddAttributeError(path.Root("allowed_domains"), "Too many domains",
				fmt.Sprintf("A library accepts at most 50 allowed domains, got %d.", len(domains)))
		}
		for _, d := range domains {
			if !streamDomainRe.MatchString(d) {
				resp.Diagnostics.AddAttributeError(path.Root("allowed_domains"), "Invalid domain",
					fmt.Sprintf("%q is not valid: use a lower-case host such as www.example.com, with no scheme, port, path or wildcard.", d))
			}
		}
	}
	if !cfg.DRM.IsNull() && !cfg.DRM.IsUnknown() {
		var d streamDRMModel
		resp.Diagnostics.Append(cfg.DRM.As(ctx, &d, basetypes.ObjectAsOptions{})...)
		if !resp.Diagnostics.HasError() && !d.Systems.IsNull() && !d.Systems.IsUnknown() {
			systems := stringSet(d.Systems)
			if len(systems) == 0 {
				resp.Diagnostics.AddAttributeError(path.Root("drm").AtName("systems"), "Invalid DRM systems",
					"At least one system is needed; leave the attribute out for all of them.")
			}
			for _, sys := range systems {
				if !slices.Contains(streamDRMSystems, sys) {
					resp.Diagnostics.AddAttributeError(path.Root("drm").AtName("systems"), "Invalid DRM system",
						fmt.Sprintf("%q is not a DRM system of CubePath Stream; use widevine, playready or fairplay.", sys))
				}
			}
		}
	}
	if !cfg.Player.IsNull() && !cfg.Player.IsUnknown() {
		var p streamPlayerModel
		resp.Diagnostics.Append(cfg.Player.As(ctx, &p, basetypes.ObjectAsOptions{})...)
		if !resp.Diagnostics.HasError() {
			validateStreamPlayer(&p, &resp.Diagnostics)
		}
	}
}

func validateStreamPlayer(p *streamPlayerModel, diags *diag.Diagnostics) {
	root := path.Root("player")
	if !p.Lang.IsNull() && !p.Lang.IsUnknown() {
		if l := p.Lang.ValueString(); l != "auto" && l != "es" && l != "en" {
			diags.AddAttributeError(root.AtName("lang"), "Invalid player language",
				fmt.Sprintf("lang must be auto, es or en, got %q.", l))
		}
	}
	if !p.Color.IsNull() && !p.Color.IsUnknown() && !streamColorRe.MatchString(p.Color.ValueString()) {
		diags.AddAttributeError(root.AtName("color"), "Invalid player color",
			fmt.Sprintf("color must be a lower-case #rrggbb value, got %q.", p.Color.ValueString()))
	}
	if !p.Controls.IsNull() && !p.Controls.IsUnknown() {
		if len(p.Controls.Elements()) == 0 {
			diags.AddAttributeError(root.AtName("controls"), "Empty controls",
				"controls needs at least one control; leave it out to keep the defaults.")
		}
		for k := range p.Controls.Elements() {
			if !containsString(streamControlIDs, k) {
				diags.AddAttributeError(root.AtName("controls"), "Invalid player control",
					fmt.Sprintf("%q is not a control; use one of: %s.", k, strings.Join(streamControlIDs, ", ")))
			}
		}
	}
	if !p.Rates.IsNull() && !p.Rates.IsUnknown() {
		rates := floatSet(p.Rates)
		hasOne := false
		for _, v := range rates {
			if math.Abs(v-1) < 1e-9 {
				hasOne = true
			}
			steps := math.Round(v / 0.05)
			if v < 0.25-1e-9 || v > 4+1e-9 || math.Abs(v-steps*0.05) > 1e-9 {
				diags.AddAttributeError(root.AtName("rates"), "Invalid playback rate",
					fmt.Sprintf("%v is not valid: rates go from 0.25 to 4 in steps of 0.05.", v))
			}
		}
		if len(rates) < 1 || len(rates) > 12 || !hasOne {
			diags.AddAttributeError(root.AtName("rates"), "Invalid playback rates",
				"Give 1 to 12 different rates, and include 1.")
		}
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func containsInt64(list []int64, n int64) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func int64Set(s types.Set) []int64 {
	var out []int64
	for _, e := range s.Elements() {
		if v, ok := e.(types.Int64); ok && !v.IsNull() && !v.IsUnknown() {
			out = append(out, v.ValueInt64())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func stringSet(s types.Set) []string {
	out := []string{}
	for _, e := range s.Elements() {
		if v, ok := e.(types.String); ok && !v.IsNull() && !v.IsUnknown() {
			out = append(out, v.ValueString())
		}
	}
	sort.Strings(out)
	return out
}

func floatSet(s types.Set) []float64 {
	var out []float64
	for _, e := range s.Elements() {
		if v, ok := e.(types.Number); ok && !v.IsNull() && !v.IsUnknown() {
			f, _ := v.ValueBigFloat().Float64()
			out = append(out, f)
		}
	}
	sort.Float64s(out)
	return out
}

// ---------------------------------------------------------------------------
// Conversions
// ---------------------------------------------------------------------------

func playerFromObject(ctx context.Context, o types.Object, diags *diag.Diagnostics) *client.StreamPlayerUI {
	if o.IsNull() || o.IsUnknown() {
		return nil
	}
	var p streamPlayerModel
	diags.Append(o.As(ctx, &p, basetypes.ObjectAsOptions{})...)
	ui := &client.StreamPlayerUI{}
	if !p.Lang.IsNull() {
		ui.Lang = p.Lang.ValueStringPointer()
	}
	if !p.Color.IsNull() {
		ui.Color = p.Color.ValueStringPointer()
	}
	if !p.Controls.IsNull() {
		ui.Controls = map[string]bool{}
		for k, v := range p.Controls.Elements() {
			if b, ok := v.(types.Bool); ok {
				ui.Controls[k] = b.ValueBool()
			}
		}
	}
	if !p.ControlsOff.IsNull() {
		ui.ControlsOff = p.ControlsOff.ValueBoolPointer()
	}
	if !p.Rates.IsNull() {
		ui.Rates = floatSet(p.Rates)
	}
	if !p.Compact.IsNull() {
		ui.Compact = p.Compact.ValueBoolPointer()
	}
	return ui
}

func streamUIEmpty(ui *client.StreamPlayerUI) bool {
	return ui == nil || (ui.Lang == nil && ui.Color == nil && len(ui.Controls) == 0 && ui.ControlsOff == nil && len(ui.Rates) == 0 && ui.Compact == nil)
}

// playerToObject maps the player settings of the API. An answer with no appearance is null,
// unless the configuration holds an empty block, which stays an empty block. Rates keep the
// planned numbers when they are the same values: a float64 round trip must not change them.
func playerToObject(api *client.StreamPlayer, prior types.Object) types.Object {
	var ui *client.StreamPlayerUI
	if api != nil {
		ui = api.UI
	}
	if streamUIEmpty(ui) {
		if prior.IsNull() || prior.IsUnknown() {
			return types.ObjectNull(streamPlayerAttrTypes)
		}
		return types.ObjectValueMust(streamPlayerAttrTypes, map[string]attr.Value{
			"lang": types.StringNull(), "color": types.StringNull(),
			"controls": types.MapNull(types.BoolType), "controls_off": types.BoolNull(),
			"rates": types.SetNull(types.NumberType), "compact": types.BoolNull(),
		})
	}
	vals := map[string]attr.Value{
		"lang": types.StringNull(), "color": types.StringNull(),
		"controls": types.MapNull(types.BoolType), "controls_off": types.BoolNull(),
		"rates": types.SetNull(types.NumberType), "compact": types.BoolNull(),
	}
	if ui.Lang != nil {
		vals["lang"] = types.StringValue(*ui.Lang)
	}
	if ui.Color != nil {
		vals["color"] = types.StringValue(*ui.Color)
	}
	if len(ui.Controls) > 0 {
		m := map[string]attr.Value{}
		for k, v := range ui.Controls {
			m[k] = types.BoolValue(v)
		}
		vals["controls"] = types.MapValueMust(types.BoolType, m)
	}
	if ui.ControlsOff != nil {
		vals["controls_off"] = types.BoolValue(*ui.ControlsOff)
	}
	if len(ui.Rates) > 0 {
		set := ratesToSet(ui.Rates)
		if !prior.IsNull() && !prior.IsUnknown() {
			if pr, ok := prior.Attributes()["rates"].(types.Set); ok && !pr.IsNull() && !pr.IsUnknown() && sameFloats(floatSet(pr), ui.Rates) {
				set = pr
			}
		}
		vals["rates"] = set
	}
	if ui.Compact != nil {
		vals["compact"] = types.BoolValue(*ui.Compact)
	}
	return types.ObjectValueMust(streamPlayerAttrTypes, vals)
}

// drmToObject maps the DRM setting: null while it is off, so that a library without the permission matches a config
// without the block.
func drmToObject(d *client.StreamDRM) types.Object {
	if d == nil || !d.Enabled {
		return types.ObjectNull(streamDRMAttrTypes)
	}
	systems := append([]string(nil), d.Systems...)
	sort.Strings(systems)
	return types.ObjectValueMust(streamDRMAttrTypes, map[string]attr.Value{"systems": stringSetValue(systems)})
}

// drmFromObject is the request of the plan's DRM block: nil when the block is absent.
func drmFromObject(ctx context.Context, obj types.Object, diags *diag.Diagnostics) *client.StreamDRMRequest {
	if obj.IsNull() || obj.IsUnknown() {
		return nil
	}
	var m streamDRMModel
	diags.Append(obj.As(ctx, &m, basetypes.ObjectAsOptions{})...)
	req := &client.StreamDRMRequest{Enabled: true}
	if !m.Systems.IsNull() && !m.Systems.IsUnknown() {
		req.Systems = stringSet(m.Systems)
	}
	return req
}

func ratesToSet(rates []float64) types.Set {
	elems := make([]attr.Value, 0, len(rates))
	for _, f := range rates {
		elems = append(elems, types.NumberValue(big.NewFloat(f)))
	}
	return types.SetValueMust(types.NumberType, elems)
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]float64(nil), a...)
	y := append([]float64(nil), b...)
	sort.Float64s(x)
	sort.Float64s(y)
	for i := range x {
		if math.Abs(x[i]-y[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func (r *streamLibraryResource) mapToState(state *streamLibraryResourceModel, lib *client.StreamLibrary) {
	state.ID = types.StringValue(lib.UUID)
	state.UUID = types.StringValue(lib.UUID)
	state.Name = types.StringValue(lib.Name)
	state.Protection = types.StringValue(lib.Protection)
	if lib.ProjectID != nil {
		state.ProjectID = types.Int64Value(*lib.ProjectID)
	} else {
		state.ProjectID = types.Int64Null()
	}
	res := make([]attr.Value, 0, len(lib.Resolutions))
	for _, h := range lib.Resolutions {
		res = append(res, types.Int64Value(h))
	}
	state.Resolutions = types.SetValueMust(types.Int64Type, res)
	doms := make([]attr.Value, 0, len(lib.AllowedDomains))
	for _, d := range lib.AllowedDomains {
		doms = append(doms, types.StringValue(d))
	}
	state.AllowedDomains = types.SetValueMust(types.StringType, doms)
	state.Player = playerToObject(lib.Player, state.Player)
	state.DRM = drmToObject(lib.DRM)
	state.Status = types.StringValue(lib.Status)
	state.DeliveryHost = types.StringPointerValue(lib.DeliveryHost)
	state.EmbedBaseURL = types.StringValue(lib.EmbedBaseURL)
	state.CreatedAt = types.StringPointerValue(lib.CreatedAt)
}

// ---------------------------------------------------------------------------
// CRUD
// ---------------------------------------------------------------------------

func (r *streamLibraryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan streamLibraryResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createReq := &client.CreateStreamLibraryRequest{
		Name:       plan.Name.ValueString(),
		Protection: plan.Protection.ValueString(),
	}
	if !plan.ProjectID.IsNull() && !plan.ProjectID.IsUnknown() {
		pid := plan.ProjectID.ValueInt64()
		createReq.ProjectID = &pid
	}
	if !plan.Resolutions.IsNull() && !plan.Resolutions.IsUnknown() {
		createReq.Resolutions = int64Set(plan.Resolutions)
	}
	createReq.DRM = drmFromObject(ctx, plan.DRM, &resp.Diagnostics)
	playerUI := playerFromObject(ctx, plan.Player, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	created, err := r.client.Stream.CreateLibrary(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError("Error creating Stream library", err.Error())
		return
	}

	// Save the ID right away so a failed wait does not leave an untracked library behind.
	plan.ID = types.StringValue(created.UUID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)

	if _, err := r.waitForActive(ctx, created.UUID, streamLibraryCreateTimeout); err != nil {
		resp.Diagnostics.AddError("Error waiting for the Stream library to become active", err.Error())
		return
	}

	if !plan.AllowedDomains.IsNull() && !plan.AllowedDomains.IsUnknown() {
		if domains := stringSet(plan.AllowedDomains); len(domains) > 0 {
			if _, err := r.client.Stream.SetAllowedDomains(ctx, created.UUID, domains); err != nil {
				resp.Diagnostics.AddError("Error setting the allowed domains of the Stream library", err.Error())
				return
			}
		}
	}
	if !streamUIEmpty(playerUI) {
		if _, err := r.client.Stream.SetPlayerUI(ctx, created.UUID, playerUI); err != nil {
			resp.Diagnostics.AddError("Error setting the player of the Stream library", err.Error())
			return
		}
	}

	lib, err := r.client.Stream.GetLibrary(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Stream library", err.Error())
		return
	}
	r.mapToState(&plan, lib)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *streamLibraryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state streamLibraryResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	lib, err := r.client.Stream.GetLibrary(ctx, state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_stream_library") {
			return
		}
		resp.Diagnostics.AddError("Error reading Stream library", err.Error())
		return
	}

	r.mapToState(&state, lib)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *streamLibraryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state streamLibraryResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	updateReq := &client.UpdateStreamLibraryRequest{}
	changed := false
	if !plan.Name.Equal(state.Name) {
		updateReq.Name = plan.Name.ValueStringPointer()
		changed = true
	}
	if !plan.Protection.IsUnknown() && !plan.Protection.Equal(state.Protection) {
		updateReq.Protection = plan.Protection.ValueStringPointer()
		changed = true
	}
	if !plan.Resolutions.IsUnknown() && !plan.Resolutions.Equal(state.Resolutions) {
		updateReq.Resolutions = int64Set(plan.Resolutions)
		changed = true
	}
	if !plan.DRM.Equal(state.DRM) {
		if req := drmFromObject(ctx, plan.DRM, &resp.Diagnostics); req != nil {
			body, err := json.Marshal(req)
			if err != nil {
				resp.Diagnostics.AddError("Error encoding the DRM setting", err.Error())
				return
			}
			updateReq.DRM = body
			changed = true
		} else {
			updateReq.DRM = client.StreamDRMOff
			changed = true
		}
	}
	if changed {
		// The API answers 409 while the library is not active (a create or a failed step still running).
		if _, err := r.waitForActive(ctx, id, streamLibraryCreateTimeout); err != nil {
			resp.Diagnostics.AddError("Error waiting for the Stream library to become active", err.Error())
			return
		}
		if _, err := r.client.Stream.UpdateLibrary(ctx, id, updateReq); err != nil {
			resp.Diagnostics.AddError("Error updating Stream library", err.Error())
			return
		}
	}

	if !plan.AllowedDomains.IsUnknown() && !plan.AllowedDomains.IsNull() && !plan.AllowedDomains.Equal(state.AllowedDomains) {
		if _, err := r.client.Stream.SetAllowedDomains(ctx, id, stringSet(plan.AllowedDomains)); err != nil {
			resp.Diagnostics.AddError("Error setting the allowed domains of the Stream library", err.Error())
			return
		}
	}

	if !plan.Player.Equal(state.Player) {
		ui := playerFromObject(ctx, plan.Player, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if streamUIEmpty(ui) {
			ui = nil // removing the block, or an empty one, resets the appearance
		}
		if _, err := r.client.Stream.SetPlayerUI(ctx, id, ui); err != nil {
			resp.Diagnostics.AddError("Error setting the player of the Stream library", err.Error())
			return
		}
	}

	lib, err := r.client.Stream.GetLibrary(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Stream library", err.Error())
		return
	}
	r.mapToState(&plan, lib)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *streamLibraryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state streamLibraryResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	// The API answers 409 while a library is provisioning. Wait for it to settle first, so that a 409 that
	// is left means the API refused the delete for another reason.
	lib, err := r.waitForSettled(ctx, id, streamLibraryCreateTimeout)
	if err != nil {
		if derr := deleteGone(r.client, err, "cubepath_stream_library"); derr == nil {
			return
		} else {
			err = derr
		}
		resp.Diagnostics.AddError("Error deleting Stream library", err.Error())
		return
	}

	accepted := false
	if lib.Status != "deleting" { // repeating the call on a deleting library only answers 202 again
		result, err := r.client.Stream.DeleteLibrary(ctx, id)
		if err != nil {
			if derr := deleteGone(r.client, err, "cubepath_stream_library"); derr == nil {
				return
			} else {
				err = derr
			}
			if isConflict(err) {
				resp.Diagnostics.AddError("The Stream library cannot be deleted",
					err.Error()+"\n\nThe API refused to delete the library. A library that still holds videos withdrawn by "+
						"CubePath (for example after an abuse report) cannot be deleted until support releases them: "+
						"contact support, then run terraform destroy again.")
				return
			}
			resp.Diagnostics.AddError("Error deleting Stream library", err.Error())
			return
		}
		accepted = true
		if result.Status == "deleted" {
			return
		}
	}

	// The library has videos: they are purged first, then its origin and zone go and the library disappears (404).
	conf := &utils.StateChangeConf{
		Pending:      []string{"deleting"},
		Target:       []string{"deleted"},
		Timeout:      streamLibraryDeleteTimeout,
		PollInterval: streamLibraryPollInterval,
		Refresh: func() (interface{}, string, error) {
			l, err := r.client.Stream.GetLibrary(ctx, id)
			if err != nil {
				if goneAfterDelete(r.client, err, accepted || lib.Status == "deleting") {
					return nil, "deleted", nil
				}
				return nil, "", r.client.NotGone(err)
			}
			return l, l.Status, nil
		},
	}
	if _, err := conf.WaitForState(ctx); err != nil {
		resp.Diagnostics.AddError("Error waiting for the Stream library to be deleted",
			err.Error()+"\n\nThe videos of the library are purged in the background; run terraform destroy again to keep "+
				"waiting. If it never finishes, the library may hold videos that CubePath withdrew: contact support.")
	}
}

func (r *streamLibraryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	lib, err := r.client.Stream.GetLibrary(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing Stream library", err.Error())
		return
	}
	var state streamLibraryResourceModel
	state.Player = types.ObjectNull(streamPlayerAttrTypes)
	r.mapToState(&state, lib)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// waitForActive polls a library until it is active. failed ends the wait with the error the API shows.
func (r *streamLibraryResource) waitForActive(ctx context.Context, id string, timeout time.Duration) (*client.StreamLibrary, error) {
	conf := &utils.StateChangeConf{
		Pending:      []string{"provisioning"},
		Target:       []string{"active"},
		Timeout:      timeout,
		PollInterval: streamLibraryPollInterval,
		Refresh: func() (interface{}, string, error) {
			lib, err := r.client.Stream.GetLibrary(ctx, id)
			if err != nil {
				return nil, "", err
			}
			if lib.Status == "failed" {
				return nil, "", streamFailed(lib)
			}
			return lib, lib.Status, nil
		},
	}
	result, err := conf.WaitForState(ctx)
	if err != nil {
		return nil, err
	}
	return result.(*client.StreamLibrary), nil
}

// waitForSettled polls a library while it is provisioning and returns it as soon as it is anything else.
func (r *streamLibraryResource) waitForSettled(ctx context.Context, id string, timeout time.Duration) (*client.StreamLibrary, error) {
	conf := &utils.StateChangeConf{
		Pending:      []string{"provisioning"},
		Target:       []string{"active", "failed", "deleting"},
		Timeout:      timeout,
		PollInterval: streamLibraryPollInterval,
		Refresh: func() (interface{}, string, error) {
			lib, err := r.client.Stream.GetLibrary(ctx, id)
			if err != nil {
				return nil, "", err
			}
			return lib, lib.Status, nil
		},
	}
	result, err := conf.WaitForState(ctx)
	if err != nil {
		return nil, err
	}
	return result.(*client.StreamLibrary), nil
}

func streamFailed(lib *client.StreamLibrary) error {
	msg := "unknown error"
	if lib.Error != nil && *lib.Error != "" {
		msg = *lib.Error
	}
	return errors.New("the library ended in failed (" + msg + "); delete it and create it again, and contact support if it happens again")
}
