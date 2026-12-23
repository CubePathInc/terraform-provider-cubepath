package provider

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/cubepath/terraform-provider-cubepath/internal/utils"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &managedDatabaseResource{}
	_ resource.ResourceWithConfigure   = &managedDatabaseResource{}
	_ resource.ResourceWithImportState = &managedDatabaseResource{}
)

const managedDatabasePollInterval = 15 * time.Second

func NewManagedDatabaseResource() resource.Resource {
	return &managedDatabaseResource{}
}

type managedDatabaseResource struct {
	client *client.Client
}

type managedDatabaseResourceModel struct {
	ID                  types.String   `tfsdk:"id"`
	ProjectID           types.Int64    `tfsdk:"project_id"`
	Name                types.String   `tfsdk:"name"`
	Label               types.String   `tfsdk:"label"`
	Engine              types.String   `tfsdk:"engine"`
	Version             types.String   `tfsdk:"version"`
	PlanUUID            types.String   `tfsdk:"plan_uuid"`
	Replicas            types.Int64    `tfsdk:"replicas"`
	Topology            types.String   `tfsdk:"topology"`
	BackupEnabled       types.Bool     `tfsdk:"backup_enabled"`
	BackupHourUTC       types.Int64    `tfsdk:"backup_hour_utc"`
	BackupRetentionDays types.Int64    `tfsdk:"backup_retention_days"`
	AllowedCIDRs        types.Set      `tfsdk:"allowed_cidrs"`
	AllowedCIDRLists    types.Set      `tfsdk:"allowed_cidr_lists"`
	AllowedCIDRsEff     types.Set      `tfsdk:"allowed_cidrs_effective"`
	Config              types.Map      `tfsdk:"config"`
	Protected           types.Bool     `tfsdk:"protected"`
	Status              types.String   `tfsdk:"status"`
	EndpointHost        types.String   `tfsdk:"endpoint_host"`
	EndpointPort        types.Int64    `tfsdk:"endpoint_port"`
	PlanName            types.String   `tfsdk:"plan_name"`
	LocationName        types.String   `tfsdk:"location_name"`
	BillingType         types.String   `tfsdk:"billing_type"`
	Timeouts            timeouts.Value `tfsdk:"timeouts"`
}

func (r *managedDatabaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_managed_database"
}

func (r *managedDatabaseResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a CubePath Managed Database: MySQL, PostgreSQL, Valkey, ClickHouse or Apache Kafka, " +
			"on one dedicated server per node (1, or 3 for high availability where the engine offers it). " +
			"The plan sets the location and the per-node size; " +
			"see the cubepath_managed_database_plans data source. Connection credentials are read with the " +
			"cubepath_managed_database_credentials data source. Destroying it deletes all its data. " +
			"Import with the database UUID; config is not readable from the API and imports empty.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The UUID of the managed database.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.Int64Attribute{
				Description:   "Project ID. Changing it forces a new database.",
				Required:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "Name, unique in the organization: 2 to 60 lowercase letters, numbers and hyphens, " +
					"starting and ending with a letter or number. Can be changed in place.",
				Required: true,
			},
			"label": schema.StringAttribute{
				Description: "Free-form label. Can be changed in place.",
				Optional:    true,
			},
			"engine": schema.StringAttribute{
				Description:   "Database engine: mysql, postgresql, valkey, clickhouse or kafka. Changing it forces a new database.",
				Required:      true,
				Validators:    []validator.String{StringOneOf("mysql", "postgresql", "valkey", "clickhouse", "kafka")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"version": schema.StringAttribute{
				Description: "Engine version, as a series (for example 8.4 for mysql or 17 for postgresql). The versions a " +
					"plan accepts are in the versions attribute of the cubepath_managed_database_plans data source. " +
					"Changing it forces a new database.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"plan_uuid": schema.StringAttribute{
				Description: "UUID of the plan (per-node size and location). Changing it to another plan of the same " +
					"engine and location resizes the database in place.",
				Required: true,
			},
			"replicas": schema.Int64Attribute{
				Description: "Number of nodes (one dedicated server each): 1, or 3 for high availability, at most the " +
					"plan's max_replicas. ClickHouse and Apache Kafka run on 1 for now. Defaults to 1. " +
					"Can be changed in place.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{Int64OneOf(1, 3)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"topology": schema.StringAttribute{
				Description: "Cluster topology. Defaults per engine: mgr for mysql, replication for postgresql and valkey, " +
					"replicated for clickhouse and kraft for kafka. Changing it forces a new database.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"backup_enabled": schema.BoolAttribute{
				Description:   "Whether backups are on. They always are: the platform backs up every database daily.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"backup_hour_utc": schema.Int64Attribute{
				Description: "Hour of the day (UTC, 0 to 23) the daily full backup starts. If omitted, the platform " +
					"chooses one.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{Int64Between(0, 23)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"backup_retention_days": schema.Int64Attribute{
				Description:   "Days to keep each backup: 1 to 30 (1 to 25 for clickhouse and kafka). Defaults to 7.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{Int64Between(1, 30)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"allowed_cidrs": schema.SetAttribute{
				Description: "Networks that can connect, as IPv4 or IPv6 CIDRs (at most 256; private, loopback, " +
					"link-local and carrier-grade NAT ranges are refused). A single address is a /32 or /128. " +
					"If omitted, the database accepts connections from any address. Can be changed in place; " +
					"removing it opens the database again.",
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{SetSizeBetween(1, 256)},
			},
			"allowed_cidr_lists": schema.SetAttribute{
				Description: "UUIDs of your Managed Lists of kind ip (at most 10) whose items are also allowed to " +
					"connect. The networks that can connect are allowed_cidrs plus the items of these lists, at " +
					"most 256 in total, and never none. Editing a list updates the database. If neither " +
					"allowed_cidrs nor allowed_cidr_lists is set, the database accepts connections from any " +
					"address. Can be changed in place.",
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{SetSizeBetween(1, 10)},
			},
			"allowed_cidrs_effective": schema.SetAttribute{
				Description: "Networks the firewall applies: allowed_cidrs plus the items of allowed_cidr_lists. " +
					"Null when any address can connect.",
				Computed:    true,
				ElementType: types.StringType,
			},
			"config": schema.MapAttribute{
				Description: "Engine parameters to tune, as strings (for example max_connections = \"500\"). Only the " +
					"parameters the platform allows can be set; some need a rolling restart. Removing a " +
					"parameter sets it back to the engine default. The API does not report the effective " +
					"values, so changes made outside Terraform are not detected.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"protected": schema.BoolAttribute{
				Description: "Deletion protection. A protected database cannot be destroyed until this is set to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"status": schema.StringAttribute{
				Description: "Status: provisioning, active, updating, scaling, degraded, error, deleting...",
				Computed:    true,
			},
			"endpoint_host": schema.StringAttribute{
				Description:   "Public address to connect to.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"endpoint_port": schema.Int64Attribute{
				Description:   "Port to connect to (3306 mysql, 5432 postgresql, 6379 valkey, 9440 clickhouse, 9092 kafka).",
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"plan_name": schema.StringAttribute{
				Description: "Name of the plan.",
				Computed:    true,
			},
			"location_name": schema.StringAttribute{
				Description:   "Location of the database, set by the plan.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"billing_type": schema.StringAttribute{
				Description:   "Billing type, inherited from the project.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true,
				Update: true,
				Delete: true,
			}),
		},
	}
}

func (r *managedDatabaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *managedDatabaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan managedDatabaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createTimeout, diags := plan.Timeouts.Create(ctx, 60*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()

	createReq := &client.CreateManagedDatabaseRequest{
		ProjectID: int(plan.ProjectID.ValueInt64()),
		Name:      plan.Name.ValueString(),
		Engine:    plan.Engine.ValueString(),
		Version:   plan.Version.ValueString(),
		PlanUUID:  plan.PlanUUID.ValueString(),
		Replicas:  knownInt(plan.Replicas),
		Topology:  knownString(plan.Topology),
	}
	hour, days := knownInt(plan.BackupHourUTC), knownInt(plan.BackupRetentionDays)
	if hour != nil || days != nil {
		createReq.Backup = &client.ManagedDatabaseBackup{HourUTC: hour}
		if days != nil {
			createReq.Backup.RetentionDays = *days
		}
	}
	createReq.AllowedCIDRs = stringsFromSet(ctx, plan.AllowedCIDRs, &resp.Diagnostics)
	createReq.AllowedCIDRLists = stringsFromSet(ctx, plan.AllowedCIDRLists, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// The platform builds a limited number of databases at a time and answers 409 meanwhile.
	var created *client.ManagedDatabase
	err := retryWhile(ctx, createTimeout, 30*time.Second, isConflict, func() error {
		var err error
		created, err = r.client.ManagedDatabases.Create(ctx, createReq)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating managed database", err.Error())
		return
	}

	// Save the ID right away so a failed wait does not leave an untracked database behind.
	plan.ID = types.StringValue(created.UUID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)

	md, err := r.waitReady(ctx, created.UUID, createTimeout)
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for the managed database to become active", err.Error())
		return
	}

	// The label is not part of the create request.
	updateReq := &client.UpdateManagedDatabaseRequest{}
	if label := knownString(plan.Label); label != nil && *label != "" {
		updateReq.Label = label
	}
	if updateReq.Label != nil {
		if err := r.client.ManagedDatabases.Update(ctx, created.UUID, updateReq); err != nil {
			resp.Diagnostics.AddError("Error updating managed database", err.Error())
			return
		}
	}

	params, d := r.configChanges(ctx, created.UUID, types.MapNull(types.StringType), plan.Config)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(params) > 0 {
		if err := r.runOperation(ctx, created.UUID, createTimeout, func() error {
			return r.client.ManagedDatabases.UpdateConfig(ctx, created.UUID, params)
		}); err != nil {
			resp.Diagnostics.AddError("Error applying the managed database configuration", err.Error())
			return
		}
	}

	if plan.Protected.ValueBool() {
		if err := r.client.ManagedDatabases.SetProtection(ctx, created.UUID, true); err != nil {
			resp.Diagnostics.AddError("Error enabling deletion protection", err.Error())
			return
		}
	}

	md, err = r.client.ManagedDatabases.Get(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading managed database", err.Error())
		return
	}
	mapManagedDatabaseToState(&plan, md)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *managedDatabaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state managedDatabaseResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	md, err := r.client.ManagedDatabases.Get(ctx, state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_managed_database") {
			return
		}
		resp.Diagnostics.AddError("Error reading managed database", err.Error())
		return
	}

	mapManagedDatabaseToState(&state, md)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *managedDatabaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state managedDatabaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateTimeout, diags := plan.Timeouts.Update(ctx, 60*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	id := state.ID.ValueString()

	// Protection off first, so the rest of the plan (or a later destroy) is not blocked by it.
	if !plan.Protected.ValueBool() && state.Protected.ValueBool() {
		if err := r.client.ManagedDatabases.SetProtection(ctx, id, false); err != nil {
			resp.Diagnostics.AddError("Error disabling deletion protection", err.Error())
			return
		}
	}

	updateReq := &client.UpdateManagedDatabaseRequest{}
	changed := false
	if !plan.Name.Equal(state.Name) {
		updateReq.Name = knownString(plan.Name)
		changed = true
	}
	if !plan.Label.Equal(state.Label) {
		label := plan.Label.ValueString() // null clears it
		updateReq.Label = &label
		changed = true
	}
	backup := &client.ManagedDatabaseBackupUpdate{}
	if !plan.BackupHourUTC.IsUnknown() && !plan.BackupHourUTC.Equal(state.BackupHourUTC) {
		backup.HourUTC = knownInt(plan.BackupHourUTC)
	}
	if !plan.BackupRetentionDays.IsUnknown() && !plan.BackupRetentionDays.Equal(state.BackupRetentionDays) {
		backup.RetentionDays = knownInt(plan.BackupRetentionDays)
	}
	if backup.HourUTC != nil || backup.RetentionDays != nil {
		updateReq.Backup = backup
		changed = true
	}
	if !sameCIDRs(ctx, plan.AllowedCIDRs, state.AllowedCIDRs) {
		cidrs := stringsFromSet(ctx, plan.AllowedCIDRs, &resp.Diagnostics)
		if len(cidrs) > 0 {
			updateReq.AllowedCIDRs = cidrs
		} else {
			updateReq.OpenToAnyAddress = true
		}
		changed = true
	}
	if !plan.AllowedCIDRLists.Equal(state.AllowedCIDRLists) {
		lists := stringsFromSet(ctx, plan.AllowedCIDRLists, &resp.Diagnostics)
		if len(lists) > 0 {
			updateReq.AllowedCIDRLists = lists
		} else {
			updateReq.ClearAllowedCIDRLists = true
		}
		changed = true
	}
	if changed {
		if err := r.client.ManagedDatabases.Update(ctx, id, updateReq); err != nil {
			resp.Diagnostics.AddError("Error updating managed database", err.Error())
			return
		}
	}

	// Scaling runs one operation at a time: plan first, then replicas.
	if !plan.PlanUUID.Equal(state.PlanUUID) {
		planUUID := plan.PlanUUID.ValueString()
		if err := r.runOperation(ctx, id, updateTimeout, func() error {
			return r.client.ManagedDatabases.Scale(ctx, id, &client.ScaleManagedDatabaseRequest{PlanUUID: &planUUID})
		}); err != nil {
			resp.Diagnostics.AddError("Error changing the managed database plan", err.Error())
			return
		}
	}
	if replicas := knownInt(plan.Replicas); replicas != nil && !plan.Replicas.Equal(state.Replicas) {
		if err := r.runOperation(ctx, id, updateTimeout, func() error {
			return r.client.ManagedDatabases.Scale(ctx, id, &client.ScaleManagedDatabaseRequest{Replicas: replicas})
		}); err != nil {
			resp.Diagnostics.AddError("Error changing the managed database replicas", err.Error())
			return
		}
	}

	params, d := r.configChanges(ctx, id, state.Config, plan.Config)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(params) > 0 {
		if err := r.runOperation(ctx, id, updateTimeout, func() error {
			return r.client.ManagedDatabases.UpdateConfig(ctx, id, params)
		}); err != nil {
			resp.Diagnostics.AddError("Error updating the managed database configuration", err.Error())
			return
		}
	}

	if plan.Protected.ValueBool() && !state.Protected.ValueBool() {
		if err := r.client.ManagedDatabases.SetProtection(ctx, id, true); err != nil {
			resp.Diagnostics.AddError("Error enabling deletion protection", err.Error())
			return
		}
	}

	md, err := r.client.ManagedDatabases.Get(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading managed database", err.Error())
		return
	}
	mapManagedDatabaseToState(&plan, md)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *managedDatabaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state managedDatabaseResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	deleteTimeout, diags := state.Timeouts.Delete(ctx, 30*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	id := state.ID.ValueString()

	// 409 while provisioning or while another operation runs: wait for it to settle.
	err := retryWhile(ctx, deleteTimeout, 30*time.Second, isConflict, func() error {
		return r.client.ManagedDatabases.Delete(ctx, id)
	})
	if err != nil {
		if err = deleteGone(r.client, err, "cubepath_managed_database"); err == nil {
			return
		}
		resp.Diagnostics.AddError("Error deleting managed database", err.Error())
		return
	}

	conf := &utils.StateChangeConf{
		Pending:      []string{"deleting"},
		Target:       []string{"deleted"},
		Timeout:      deleteTimeout,
		PollInterval: managedDatabasePollInterval,
		Refresh: func() (interface{}, string, error) {
			md, err := r.client.ManagedDatabases.Get(ctx, id)
			if err != nil {
				// Our DELETE was accepted: not found is the expected outcome, limited token or not.
				if goneAfterDelete(r.client, err, true) {
					return nil, "deleted", nil
				}
				return nil, "", r.client.NotGone(err)
			}
			return md, md.Status, nil
		},
	}
	if _, err := conf.WaitForState(ctx); err != nil {
		resp.Diagnostics.AddError("Error waiting for the managed database to be deleted", err.Error())
	}
}

func (r *managedDatabaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// waitReady waits for a managed database to be active (or degraded, which still serves).
func (r *managedDatabaseResource) waitReady(ctx context.Context, id string, timeout time.Duration) (*client.ManagedDatabase, error) {
	conf := &utils.StateChangeConf{
		Pending:      []string{"provisioning", "updating", "scaling", "backing_up", "restoring"},
		Target:       []string{"active", "degraded"},
		Timeout:      timeout,
		PollInterval: managedDatabasePollInterval,
		Refresh: func() (interface{}, string, error) {
			md, err := r.client.ManagedDatabases.Get(ctx, id)
			if err != nil {
				return nil, "", err
			}
			if md.Status == "error" {
				return nil, "", fmt.Errorf("the managed database ended in error; contact support or destroy it")
			}
			return md, md.Status, nil
		},
	}
	result, err := conf.WaitForState(ctx)
	if err != nil {
		return nil, err
	}
	return result.(*client.ManagedDatabase), nil
}

// runOperation starts an asynchronous operation (retrying while another one runs) and waits
// for the database to be ready again.
func (r *managedDatabaseResource) runOperation(ctx context.Context, id string, timeout time.Duration, start func() error) error {
	if err := retryWhile(ctx, timeout, 20*time.Second, isConflict, start); err != nil {
		return err
	}
	// The status flips right away, but give the task a moment to be picked up.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	_, err := r.waitReady(ctx, id, timeout)
	return err
}

// configChanges returns the parameters to send so the database matches the planned config:
// new and changed values, and the engine default for removed ones. Values are converted to
// the type the API describes for each parameter.
func (r *managedDatabaseResource) configChanges(ctx context.Context, id string, oldConfig, newConfig types.Map) (map[string]interface{}, diag.Diagnostics) {
	var diags diag.Diagnostics
	oldValues := map[string]string{}
	newValues := map[string]string{}
	if !oldConfig.IsNull() && !oldConfig.IsUnknown() {
		diags.Append(oldConfig.ElementsAs(ctx, &oldValues, false)...)
	}
	if !newConfig.IsNull() && !newConfig.IsUnknown() {
		diags.Append(newConfig.ElementsAs(ctx, &newValues, false)...)
	}
	if diags.HasError() {
		return nil, diags
	}

	changed := map[string]string{}
	var removed []string
	for k, v := range newValues {
		if old, ok := oldValues[k]; !ok || old != v {
			changed[k] = v
		}
	}
	for k := range oldValues {
		if _, ok := newValues[k]; !ok {
			removed = append(removed, k)
		}
	}
	if len(changed) == 0 && len(removed) == 0 {
		return nil, diags
	}

	cfg, err := r.client.ManagedDatabases.GetConfig(ctx, id)
	if err != nil {
		diags.AddError("Error reading the managed database configuration", err.Error())
		return nil, diags
	}
	params, err := buildConfigParams(cfg, changed, removed)
	if err != nil {
		diags.AddAttributeError(path.Root("config"), "Invalid managed database configuration", err.Error())
		return nil, diags
	}
	return params, diags
}

// buildConfigParams converts configured string values to the types of the engine
// parameters, and resets removed parameters to their default.
func buildConfigParams(cfg *client.ManagedDatabaseConfig, changed map[string]string, removed []string) (map[string]interface{}, error) {
	params := map[string]interface{}{}
	var unknown []string
	for k, v := range changed {
		p, ok := cfg.Params[k]
		if !ok {
			unknown = append(unknown, k)
			continue
		}
		switch p.Type {
		case "int":
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be an integer, got %q", k, v)
			}
			params[k] = n
		case "float":
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be a number, got %q", k, v)
			}
			params[k] = f
		default:
			params[k] = v
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		allowed := make([]string, 0, len(cfg.Params))
		for k := range cfg.Params {
			allowed = append(allowed, k)
		}
		sort.Strings(allowed)
		return nil, fmt.Errorf("unknown or non-tunable parameters for engine %s: %s. Allowed: %s",
			cfg.Engine, strings.Join(unknown, ", "), strings.Join(allowed, ", "))
	}
	for _, k := range removed {
		p, ok := cfg.Params[k]
		if !ok || len(p.Default) == 0 || string(p.Default) == "null" {
			continue
		}
		params[k] = p.Default
	}
	return params, nil
}

func mapManagedDatabaseToState(state *managedDatabaseResourceModel, md *client.ManagedDatabase) {
	state.ID = types.StringValue(md.UUID)
	state.ProjectID = types.Int64Value(int64(md.ProjectID))
	state.Name = types.StringValue(md.Name)
	state.Label = stringOrNull(md.Label)
	state.Engine = types.StringValue(md.Engine)
	state.Version = types.StringValue(md.Version)
	state.Topology = types.StringValue(md.Topology)
	state.Replicas = types.Int64Value(int64(md.Replicas))
	state.Status = types.StringValue(md.Status)
	state.BackupEnabled = types.BoolValue(md.BackupEnabled)
	if md.BackupHourUTC != nil {
		state.BackupHourUTC = types.Int64Value(int64(*md.BackupHourUTC))
	} else {
		state.BackupHourUTC = types.Int64Null()
	}
	state.AllowedCIDRs = allowedCIDRsFromAPI(state.AllowedCIDRs, md.AllowedCIDRs)
	state.AllowedCIDRLists = plainStringSet(md.AllowedCIDRLists)
	state.AllowedCIDRsEff = plainStringSet(md.AllowedCIDRsEffective)
	state.BackupRetentionDays = types.Int64Value(int64(md.BackupRetentionDays))
	state.Protected = types.BoolValue(md.Protected)
	state.BillingType = types.StringValue(md.BillingType)
	if md.Plan != nil {
		state.PlanUUID = types.StringValue(md.Plan.UUID)
		state.PlanName = types.StringValue(md.Plan.Name)
	} else {
		state.PlanName = types.StringNull()
	}
	if md.Location != nil {
		state.LocationName = types.StringValue(md.Location.LocationName)
	} else {
		state.LocationName = types.StringNull()
	}
	state.EndpointHost = stringOrNull(md.EndpointHost)
	if md.EndpointPort != nil {
		state.EndpointPort = types.Int64Value(int64(*md.EndpointPort))
	} else {
		state.EndpointPort = types.Int64Null()
	}
	if state.Config.IsUnknown() {
		state.Config = types.MapNull(types.StringType)
	}
}
