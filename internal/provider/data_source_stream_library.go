package provider

import (
	"context"
	"fmt"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSource              = &streamLibraryDataSource{}
	_ datasource.DataSourceWithConfigure = &streamLibraryDataSource{}
	_ datasource.DataSource              = &streamLibrariesDataSource{}
	_ datasource.DataSourceWithConfigure = &streamLibrariesDataSource{}
)

var streamWatermarkAttrTypes = map[string]attr.Type{
	"position":   types.StringType,
	"scale_pct":  types.Float64Type,
	"opacity":    types.Float64Type,
	"width":      types.Int64Type,
	"height":     types.Int64Type,
	"bytes":      types.Int64Type,
	"updated_at": types.StringType,
}

func configureStreamDataSource(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) *client.Client {
	if req.ProviderData == nil {
		return nil
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return nil
	}
	return c
}

func streamWatermarkToObject(w *client.StreamWatermark) types.Object {
	if w == nil {
		return types.ObjectNull(streamWatermarkAttrTypes)
	}
	return types.ObjectValueMust(streamWatermarkAttrTypes, map[string]attr.Value{
		"position":   types.StringPointerValue(w.Position),
		"scale_pct":  types.Float64PointerValue(w.ScalePct),
		"opacity":    types.Float64PointerValue(w.Opacity),
		"width":      types.Int64PointerValue(w.Width),
		"height":     types.Int64PointerValue(w.Height),
		"bytes":      types.Int64PointerValue(w.Bytes),
		"updated_at": types.StringPointerValue(w.UpdatedAt),
	})
}

// streamLibraryCommonAttrs are the computed attributes of a library, shared by the two data sources.
func streamLibraryCommonAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"protection": schema.StringAttribute{Description: "signed or public.", Computed: true},
		"project_id": schema.Int64Attribute{Description: "Project of the library.", Computed: true},
		"resolutions": schema.SetAttribute{
			Description: "Heights, in pixels, that new videos are encoded in.", ElementType: types.Int64Type, Computed: true,
		},
		"status":         schema.StringAttribute{Description: "provisioning, active, failed or deleting.", Computed: true},
		"error":          schema.StringAttribute{Description: "Public code of the failure of a failed library, empty otherwise.", Computed: true},
		"delivery_host":  schema.StringAttribute{Description: "Host that delivers the videos of the library.", Computed: true},
		"embed_base_url": schema.StringAttribute{Description: "Base URL of the embedded player.", Computed: true},
		"created_at":     schema.StringAttribute{Description: "Creation time (ISO 8601).", Computed: true},
		"video_count":    schema.Int64Attribute{Description: "Videos in the library that are not in the trash.", Computed: true},
		"watermark": schema.SingleNestedAttribute{
			Description: "Watermark of the library, null when it has none.",
			Computed:    true,
			Attributes: map[string]schema.Attribute{
				"position":   schema.StringAttribute{Description: "Position of the mark.", Computed: true},
				"scale_pct":  schema.Float64Attribute{Description: "Size of the mark, as a percentage.", Computed: true},
				"opacity":    schema.Float64Attribute{Description: "Opacity of the mark.", Computed: true},
				"width":      schema.Int64Attribute{Description: "Width of the image in pixels.", Computed: true},
				"height":     schema.Int64Attribute{Description: "Height of the image in pixels.", Computed: true},
				"bytes":      schema.Int64Attribute{Description: "Size of the image in bytes.", Computed: true},
				"updated_at": schema.StringAttribute{Description: "When the image was last changed.", Computed: true},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// cubepath_stream_library
// ---------------------------------------------------------------------------

func NewStreamLibraryDataSource() datasource.DataSource {
	return &streamLibraryDataSource{}
}

type streamLibraryDataSource struct {
	client *client.Client
}

type streamLibraryDataSourceModel struct {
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
	Error          types.String `tfsdk:"error"`
	DeliveryHost   types.String `tfsdk:"delivery_host"`
	EmbedBaseURL   types.String `tfsdk:"embed_base_url"`
	CreatedAt      types.String `tfsdk:"created_at"`
	VideoCount     types.Int64  `tfsdk:"video_count"`
	Watermark      types.Object `tfsdk:"watermark"`
}

func (d *streamLibraryDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stream_library"
}

func (d *streamLibraryDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := streamLibraryCommonAttrs()
	attrs["id"] = schema.StringAttribute{Description: "The UUID of the library.", Computed: true}
	attrs["uuid"] = schema.StringAttribute{
		Description: "UUID of the library to look up. Set either uuid or name.", Optional: true, Computed: true,
	}
	attrs["name"] = schema.StringAttribute{
		Description: "Name of the library to look up. Set either uuid or name.", Optional: true, Computed: true,
	}
	attrs["allowed_domains"] = schema.SetAttribute{
		Description: "Domains that may embed the player; empty when any site may.", ElementType: types.StringType, Computed: true,
	}
	attrs["player"] = schema.SingleNestedAttribute{
		Description: "Appearance of the embedded player, null when it keeps the defaults.",
		Computed:    true,
		Attributes: map[string]schema.Attribute{
			"lang":         schema.StringAttribute{Description: "Language of the player.", Computed: true},
			"color":        schema.StringAttribute{Description: "Accent color.", Computed: true},
			"controls":     schema.MapAttribute{Description: "Controls shown or hidden.", ElementType: types.BoolType, Computed: true},
			"controls_off": schema.BoolAttribute{Description: "Whether all the controls are hidden.", Computed: true},
			"rates":        schema.SetAttribute{Description: "Playback speeds offered.", ElementType: types.NumberType, Computed: true},
			"compact":      schema.BoolAttribute{Description: "Compact layout of the controls.", Computed: true},
		},
	}
	attrs["drm"] = schema.SingleNestedAttribute{
		Description: "DRM of the videos encoded from now on, null when it is off.",
		Computed:    true,
		Attributes: map[string]schema.Attribute{
			"systems": schema.SetAttribute{Description: "DRM systems packaged: widevine, playready, fairplay.", ElementType: types.StringType, Computed: true},
		},
	}
	resp.Schema = schema.Schema{
		Description: "Looks up a CubePath Stream video library by UUID or by name.",
		Attributes:  attrs,
	}
}

func (d *streamLibraryDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if c := configureStreamDataSource(req, resp); c != nil {
		d.client = c
	}
}

func (d *streamLibraryDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg streamLibraryDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hasUUID := !cfg.UUID.IsNull() && cfg.UUID.ValueString() != ""
	hasName := !cfg.Name.IsNull() && cfg.Name.ValueString() != ""
	if hasUUID == hasName {
		resp.Diagnostics.AddError("Invalid configuration", "Set exactly one of uuid or name.")
		return
	}

	uuid := cfg.UUID.ValueString()
	if hasName {
		libs, err := d.client.Stream.ListLibraries(ctx)
		if err != nil {
			resp.Diagnostics.AddError("Error listing Stream libraries", err.Error())
			return
		}
		uuid = ""
		for _, l := range libs {
			if l.Name == cfg.Name.ValueString() {
				uuid = l.UUID
				break
			}
		}
		if uuid == "" {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Stream library not found",
				fmt.Sprintf("No Stream library is named %q in this organization.", cfg.Name.ValueString()))
			return
		}
	}

	lib, err := d.client.Stream.GetLibrary(ctx, uuid)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Stream library", d.client.NotGone(err).Error())
		return
	}
	state := streamLibraryDataSourceModel{
		ID:           types.StringValue(lib.UUID),
		UUID:         types.StringValue(lib.UUID),
		Name:         types.StringValue(lib.Name),
		Protection:   types.StringValue(lib.Protection),
		ProjectID:    types.Int64PointerValue(lib.ProjectID),
		Status:       types.StringValue(lib.Status),
		Error:        types.StringPointerValue(lib.Error),
		DeliveryHost: types.StringPointerValue(lib.DeliveryHost),
		EmbedBaseURL: types.StringValue(lib.EmbedBaseURL),
		CreatedAt:    types.StringPointerValue(lib.CreatedAt),
		VideoCount:   types.Int64PointerValue(lib.VideoCount),
		Watermark:    streamWatermarkToObject(lib.Watermark),
		Player:       playerToObject(lib.Player, types.ObjectNull(streamPlayerAttrTypes)),
		DRM:          drmToObject(lib.DRM),
	}
	state.Resolutions = resolutionsToSet(lib.Resolutions)
	state.AllowedDomains = domainsToSet(lib.AllowedDomains)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func resolutionsToSet(res []int64) types.Set {
	vals := make([]attr.Value, 0, len(res))
	for _, h := range res {
		vals = append(vals, types.Int64Value(h))
	}
	return types.SetValueMust(types.Int64Type, vals)
}

func domainsToSet(domains []string) types.Set {
	vals := make([]attr.Value, 0, len(domains))
	for _, d := range domains {
		vals = append(vals, types.StringValue(d))
	}
	return types.SetValueMust(types.StringType, vals)
}

// ---------------------------------------------------------------------------
// cubepath_stream_libraries
// ---------------------------------------------------------------------------

func NewStreamLibrariesDataSource() datasource.DataSource {
	return &streamLibrariesDataSource{}
}

type streamLibrariesDataSource struct {
	client *client.Client
}

type streamLibrariesDataSourceModel struct {
	ID        types.String             `tfsdk:"id"`
	Libraries []streamLibraryListModel `tfsdk:"libraries"`
}

// The list answer of the API has no allowed domains and no player settings: use cubepath_stream_library for them.
type streamLibraryListModel struct {
	UUID         types.String `tfsdk:"uuid"`
	Name         types.String `tfsdk:"name"`
	Protection   types.String `tfsdk:"protection"`
	ProjectID    types.Int64  `tfsdk:"project_id"`
	Resolutions  types.Set    `tfsdk:"resolutions"`
	Status       types.String `tfsdk:"status"`
	Error        types.String `tfsdk:"error"`
	DeliveryHost types.String `tfsdk:"delivery_host"`
	EmbedBaseURL types.String `tfsdk:"embed_base_url"`
	CreatedAt    types.String `tfsdk:"created_at"`
	VideoCount   types.Int64  `tfsdk:"video_count"`
	Watermark    types.Object `tfsdk:"watermark"`
}

func (d *streamLibrariesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stream_libraries"
}

func (d *streamLibrariesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := streamLibraryCommonAttrs()
	attrs["uuid"] = schema.StringAttribute{Description: "UUID of the library.", Computed: true}
	attrs["name"] = schema.StringAttribute{Description: "Name of the library.", Computed: true}
	resp.Schema = schema.Schema{
		Description: "Lists the CubePath Stream video libraries of the organization (not the deleted ones), oldest first. " +
			"The allowed domains and the player settings are not in the list: read one library with cubepath_stream_library.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "Placeholder identifier.", Computed: true},
			"libraries": schema.ListNestedAttribute{
				Description:  "The libraries.",
				Computed:     true,
				NestedObject: schema.NestedAttributeObject{Attributes: attrs},
			},
		},
	}
}

func (d *streamLibrariesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if c := configureStreamDataSource(req, resp); c != nil {
		d.client = c
	}
}

func (d *streamLibrariesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	libs, err := d.client.Stream.ListLibraries(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error listing Stream libraries", err.Error())
		return
	}
	state := streamLibrariesDataSourceModel{ID: types.StringValue("stream_libraries")}
	state.Libraries = make([]streamLibraryListModel, 0, len(libs))
	for _, l := range libs {
		state.Libraries = append(state.Libraries, streamLibraryListModel{
			UUID:         types.StringValue(l.UUID),
			Name:         types.StringValue(l.Name),
			Protection:   types.StringValue(l.Protection),
			ProjectID:    types.Int64PointerValue(l.ProjectID),
			Resolutions:  resolutionsToSet(l.Resolutions),
			Status:       types.StringValue(l.Status),
			Error:        types.StringPointerValue(l.Error),
			DeliveryHost: types.StringPointerValue(l.DeliveryHost),
			EmbedBaseURL: types.StringValue(l.EmbedBaseURL),
			CreatedAt:    types.StringPointerValue(l.CreatedAt),
			VideoCount:   types.Int64PointerValue(l.VideoCount),
			Watermark:    streamWatermarkToObject(l.Watermark),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
