package provider

import (
	"context"
	"fmt"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Topics and ACL rules of Apache Kafka are applied inside the cluster by an asynchronous
// task, like logical databases and users (see waitForObject).

var (
	_ resource.Resource                = &managedDatabaseTopicResource{}
	_ resource.ResourceWithConfigure   = &managedDatabaseTopicResource{}
	_ resource.ResourceWithImportState = &managedDatabaseTopicResource{}
	_ resource.ResourceWithModifyPlan  = &managedDatabaseTopicResource{}
	_ resource.Resource                = &managedDatabaseACLResource{}
	_ resource.ResourceWithConfigure   = &managedDatabaseACLResource{}
	_ resource.ResourceWithImportState = &managedDatabaseACLResource{}
)

// ---- cubepath_managed_database_topic ----

func NewManagedDatabaseTopicResource() resource.Resource {
	return &managedDatabaseTopicResource{}
}

type managedDatabaseTopicResource struct {
	client *client.Client
}

type managedDatabaseTopicModel struct {
	ID                types.String `tfsdk:"id"`
	ManagedDatabaseID types.String `tfsdk:"managed_database_id"`
	Name              types.String `tfsdk:"name"`
	Partitions        types.Int64  `tfsdk:"partitions"`
	RetentionMs       types.Int64  `tfsdk:"retention_ms"`
	RetentionBytes    types.Int64  `tfsdk:"retention_bytes"`
	CleanupPolicy     types.String `tfsdk:"cleanup_policy"`
	MaxMessageBytes   types.Int64  `tfsdk:"max_message_bytes"`
	ReplicationFactor types.Int64  `tfsdk:"replication_factor"`
	Status            types.String `tfsdk:"status"`
}

func (r *managedDatabaseTopicResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_managed_database_topic"
}

func (r *managedDatabaseTopicResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a topic of an Apache Kafka managed database. Destroying it deletes its messages. " +
			"Topics created with your own Kafka client are adopted by the platform and can be imported with " +
			"managed_database_id/topic_id. A database holds at most 6000 topics.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The UUID of the topic.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"managed_database_id": schema.StringAttribute{
				Description:   "UUID of the managed database (engine kafka). Changing it forces a new topic.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "Topic name: 1 to 249 letters, digits, dots, underscores and hyphens. It cannot start with " +
					"two underscores, and it cannot differ from another topic only by a dot against an underscore. " +
					"Changing it forces a new topic.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"partitions": schema.Int64Attribute{
				Description: "Number of partitions, from 1 to the cap of the plan (50 by default; see the limits of the " +
					"cubepath_managed_database_plans data source). It can only grow: a lower value is refused " +
					"when planning, because it would mean deleting the topic.",
				Required:   true,
				Validators: []validator.Int64{Int64Between(1, 100000)},
			},
			"retention_ms": schema.Int64Attribute{
				Description: "How long a message is kept, in milliseconds: from 3600000 (1 hour) to 31536000000 " +
					"(365 days). If omitted, the default of the cluster applies.",
				Optional:   true,
				Validators: []validator.Int64{Int64Between(3600000, 31536000000)},
			},
			"retention_bytes": schema.Int64Attribute{
				Description: "Bytes kept per partition and per replica (not per topic), at least 1048576. If omitted, " +
					"the platform sets the largest value the disk of the plan allows.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{Int64Between(1048576, 1<<62)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"cleanup_policy": schema.StringAttribute{
				Description: "delete (default) removes old messages, compact keeps the last message of each key and " +
					"compact,delete does both.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("delete"),
				Validators: []validator.String{StringOneOf("delete", "compact", "compact,delete")},
			},
			"max_message_bytes": schema.Int64Attribute{
				Description: "Largest message accepted, in bytes: from 1024 to 16777216. If omitted, the default of " +
					"the cluster applies.",
				Optional:   true,
				Validators: []validator.Int64{Int64Between(1024, 16777216)},
			},
			"replication_factor": schema.Int64Attribute{
				Description:   "Copies of each partition: the number of servers of the database.",
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status": schema.StringAttribute{
				Description: "Status: pending, active, error or deleting.",
				Computed:    true,
			},
		},
	}
}

func (r *managedDatabaseTopicResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

// ModifyPlan refuses to lower the partitions of a topic: Kafka cannot do it, and the only way
// would be to delete the topic and lose its messages.
func (r *managedDatabaseTopicResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state managedDatabaseTopicModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := partitionsDecrease(plan.Partitions, state.Partitions); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("partitions"), "Partitions cannot be lowered", msg)
	}
}

// partitionsDecrease explains why a plan lowers the partitions of a topic, or returns "".
func partitionsDecrease(plan, state types.Int64) string {
	if plan.IsUnknown() || plan.IsNull() || state.IsNull() || plan.ValueInt64() >= state.ValueInt64() {
		return ""
	}
	return fmt.Sprintf("The topic has %d partitions and the configuration asks for %d. Partitions can only grow; "+
		"to get fewer, delete the topic (and its messages) and create it again.", state.ValueInt64(), plan.ValueInt64())
}

func topicStatusRefresh(ctx context.Context, c *client.Client, mdID, id string) func() (string, error) {
	return func() (string, error) {
		topic, err := c.ManagedDatabases.GetTopic(ctx, mdID, id)
		if err != nil {
			return "", err
		}
		return topic.Status, nil
	}
}

func (r *managedDatabaseTopicResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan managedDatabaseTopicModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mdID := plan.ManagedDatabaseID.ValueString()

	createReq := &client.CreateManagedDatabaseTopicRequest{
		Name:       plan.Name.ValueString(),
		Partitions: int(plan.Partitions.ValueInt64()),
	}
	if v := int64Ptr(plan.RetentionMs); v != nil {
		createReq.RetentionMs = v
	}
	if v := int64Ptr(plan.RetentionBytes); v != nil {
		createReq.RetentionBytes = v
	}
	if v := knownString(plan.CleanupPolicy); v != nil {
		createReq.CleanupPolicy = *v
	}
	if v := int64Ptr(plan.MaxMessageBytes); v != nil {
		createReq.MaxMessageBytes = v
	}

	created, err := r.client.ManagedDatabases.CreateTopic(ctx, mdID, createReq)
	if err != nil {
		resp.Diagnostics.AddError("Error creating topic", err.Error())
		return
	}
	plan.ID = types.StringValue(created.UUID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("managed_database_id"), plan.ManagedDatabaseID)...)

	if err := waitForObject(ctx, []string{"pending"}, []string{"active"}, topicStatusRefresh(ctx, r.client, mdID, created.UUID)); err != nil {
		resp.Diagnostics.AddError("Error waiting for the topic to be created", err.Error())
		return
	}

	topic, err := r.client.ManagedDatabases.GetTopic(ctx, mdID, created.UUID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading topic", err.Error())
		return
	}
	mapManagedDatabaseTopic(&plan, topic)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *managedDatabaseTopicResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state managedDatabaseTopicModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	topic, err := r.client.ManagedDatabases.GetTopic(ctx, state.ManagedDatabaseID.ValueString(), state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_managed_database_kafka") {
			return
		}
		resp.Diagnostics.AddError("Error reading topic", err.Error())
		return
	}
	mapManagedDatabaseTopic(&state, topic)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// buildTopicUpdate returns what has to be sent so the topic matches the plan, and whether
// that is anything. A setting removed from the configuration goes back to the default of
// the cluster. retention_bytes is calculated by the platform when omitted, so removing it
// changes nothing.
func buildTopicUpdate(plan, state managedDatabaseTopicModel) (*client.UpdateManagedDatabaseTopicRequest, bool) {
	change := &client.UpdateManagedDatabaseTopicRequest{}
	changed := false
	if !plan.Partitions.Equal(state.Partitions) {
		change.Partitions = knownInt(plan.Partitions)
		changed = true
	}
	if !plan.RetentionMs.Equal(state.RetentionMs) {
		if plan.RetentionMs.IsNull() {
			change.ResetToDefault = append(change.ResetToDefault, "retention_ms")
		} else {
			change.RetentionMs = int64Ptr(plan.RetentionMs)
		}
		changed = true
	}
	if !plan.RetentionBytes.IsUnknown() && !plan.RetentionBytes.IsNull() && !plan.RetentionBytes.Equal(state.RetentionBytes) {
		change.RetentionBytes = int64Ptr(plan.RetentionBytes)
		changed = true
	}
	if !plan.CleanupPolicy.IsUnknown() && !plan.CleanupPolicy.Equal(state.CleanupPolicy) {
		change.CleanupPolicy = knownString(plan.CleanupPolicy)
		changed = true
	}
	if !plan.MaxMessageBytes.Equal(state.MaxMessageBytes) {
		if plan.MaxMessageBytes.IsNull() {
			change.ResetToDefault = append(change.ResetToDefault, "max_message_bytes")
		} else {
			change.MaxMessageBytes = int64Ptr(plan.MaxMessageBytes)
		}
		changed = true
	}
	return change, changed
}

func (r *managedDatabaseTopicResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state managedDatabaseTopicModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mdID, id := state.ManagedDatabaseID.ValueString(), state.ID.ValueString()

	if change, changed := buildTopicUpdate(plan, state); changed {
		// 409 while the topic is still being applied: try again until it is active
		err := retryWhile(ctx, managedDatabaseObjectTimeout, managedDatabaseObjectPollInterval, isConflict, func() error {
			return r.client.ManagedDatabases.UpdateTopic(ctx, mdID, id, change)
		})
		if err != nil {
			resp.Diagnostics.AddError("Error updating topic", err.Error())
			return
		}
		if err := waitForObject(ctx, []string{"pending"}, []string{"active"}, topicStatusRefresh(ctx, r.client, mdID, id)); err != nil {
			resp.Diagnostics.AddError("Error waiting for the topic to be updated", err.Error())
			return
		}
	}

	topic, err := r.client.ManagedDatabases.GetTopic(ctx, mdID, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading topic", err.Error())
		return
	}
	mapManagedDatabaseTopic(&plan, topic)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *managedDatabaseTopicResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state managedDatabaseTopicModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mdID, id := state.ManagedDatabaseID.ValueString(), state.ID.ValueString()

	err := r.client.ManagedDatabases.DeleteTopic(ctx, mdID, id)
	accepted := err == nil              // a 409 is a delete that somebody else started
	if err != nil && !isConflict(err) { // 409: already being deleted
		if err = deleteGone(r.client, err, "cubepath_managed_database_kafka"); err == nil {
			return
		}
		resp.Diagnostics.AddError("Error deleting topic", err.Error())
		return
	}

	err = waitForObject(ctx, []string{"deleting", "active", "pending"}, []string{"deleted"}, func() (string, error) {
		status, err := topicStatusRefresh(ctx, r.client, mdID, id)()
		if goneAfterDelete(r.client, err, accepted) {
			return "deleted", nil
		}
		return status, r.client.NotGone(err)
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for the topic to be deleted", err.Error())
	}
}

func (r *managedDatabaseTopicResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	mdID, id, err := splitImportID(req.ID, "managed_database_id/topic_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("managed_database_id"), mdID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func mapManagedDatabaseTopic(state *managedDatabaseTopicModel, topic *client.ManagedDatabaseTopic) {
	state.ID = types.StringValue(topic.UUID)
	state.Name = types.StringValue(topic.Name)
	state.Partitions = types.Int64Value(int64(topic.Partitions))
	state.RetentionMs = int64OrNull(topic.RetentionMs)
	state.RetentionBytes = int64OrNull(topic.RetentionBytes)
	state.CleanupPolicy = types.StringValue(topic.CleanupPolicy)
	state.MaxMessageBytes = int64OrNull(topic.MaxMessageBytes)
	state.ReplicationFactor = types.Int64Value(int64(topic.ReplicationFactor))
	state.Status = types.StringValue(topic.Status)
}

// ---- cubepath_managed_database_acl ----

func NewManagedDatabaseACLResource() resource.Resource {
	return &managedDatabaseACLResource{}
}

type managedDatabaseACLResource struct {
	client *client.Client
}

type managedDatabaseACLModel struct {
	ID                types.String `tfsdk:"id"`
	ManagedDatabaseID types.String `tfsdk:"managed_database_id"`
	UserID            types.String `tfsdk:"user_id"`
	Role              types.String `tfsdk:"role"`
	TopicPatternType  types.String `tfsdk:"topic_pattern_type"`
	TopicPattern      types.String `tfsdk:"topic_pattern"`
	GroupPatternType  types.String `tfsdk:"group_pattern_type"`
	GroupPattern      types.String `tfsdk:"group_pattern"`
	Status            types.String `tfsdk:"status"`
}

func (r *managedDatabaseACLResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_managed_database_acl"
}

func (r *managedDatabaseACLResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Manages an access rule of a user of an Apache Kafka managed database: what the user can do on the " +
			"topics that match a name or a prefix. A user can do nothing until it has a rule. A rule cannot be " +
			"changed: any change creates a new one. Import with managed_database_id/acl_id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The UUID of the rule.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"managed_database_id": schema.StringAttribute{
				Description:   "UUID of the managed database (engine kafka). Changing it forces a new rule.",
				Required:      true,
				PlanModifiers: replace,
			},
			"user_id": schema.StringAttribute{
				Description:   "UUID of the user (cubepath_managed_database_user) the rule is for. Changing it forces a new rule.",
				Required:      true,
				PlanModifiers: replace,
			},
			"role": schema.StringAttribute{
				Description: "producer writes, consumer reads (and uses its consumer groups), producer_consumer does " +
					"both and admin both plus reading the configuration of the topics it matches and deleting their consumer " +
					"groups. admin does not create, change or delete topics (cubepath_managed_database_topic does). With a " +
					"prefixed pattern every role but consumer can also create topics under the prefix with its own Kafka " +
					"client. Changing it forces a new rule.",
				Required:      true,
				Validators:    []validator.String{StringOneOf("producer", "consumer", "producer_consumer", "admin")},
				PlanModifiers: replace,
			},
			"topic_pattern_type": schema.StringAttribute{
				Description:   "literal (the topic_pattern is a topic name) or prefixed (it is the start of the names). Changing it forces a new rule.",
				Required:      true,
				Validators:    []validator.String{StringOneOf("literal", "prefixed")},
				PlanModifiers: replace,
			},
			"topic_pattern": schema.StringAttribute{
				Description: "The topic name or its start: 1 to 249 letters, digits, dots, underscores and hyphens. A " +
					"single * with literal means every topic. Changing it forces a new rule.",
				Required:      true,
				PlanModifiers: replace,
			},
			"group_pattern_type": schema.StringAttribute{
				Description: "literal or prefixed, for the consumer groups of the rule. Only for the roles that read " +
					"(consumer, producer_consumer, admin); set it together with group_pattern, or neither to use " +
					"the topic pattern. Changing it forces a new rule.",
				Optional:      true,
				Validators:    []validator.String{StringOneOf("literal", "prefixed")},
				PlanModifiers: replace,
			},
			"group_pattern": schema.StringAttribute{
				Description:   "Name or start of the consumer groups of the rule. Changing it forces a new rule.",
				Optional:      true,
				PlanModifiers: replace,
			},
			"status": schema.StringAttribute{
				Description: "Status: pending, active, error or deleting.",
				Computed:    true,
			},
		},
	}
}

func (r *managedDatabaseACLResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

func aclStatusRefresh(ctx context.Context, c *client.Client, mdID, id string) func() (string, error) {
	return func() (string, error) {
		acl, err := c.ManagedDatabases.GetACL(ctx, mdID, id)
		if err != nil {
			return "", err
		}
		return acl.Status, nil
	}
}

func (r *managedDatabaseACLResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan managedDatabaseACLModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mdID := plan.ManagedDatabaseID.ValueString()

	createReq := &client.CreateManagedDatabaseACLRequest{
		UserUUID:         plan.UserID.ValueString(),
		Role:             plan.Role.ValueString(),
		TopicPatternType: plan.TopicPatternType.ValueString(),
		TopicPattern:     plan.TopicPattern.ValueString(),
		GroupPatternType: plan.GroupPatternType.ValueString(),
		GroupPattern:     plan.GroupPattern.ValueString(),
	}
	// The user of the rule may still be applying a change (409): try again until it is active.
	var created *client.ManagedDatabaseACL
	err := retryWhile(ctx, managedDatabaseObjectTimeout, managedDatabaseObjectPollInterval, isConflict, func() error {
		var err error
		created, err = r.client.ManagedDatabases.CreateACL(ctx, mdID, createReq)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating ACL rule", err.Error())
		return
	}
	plan.ID = types.StringValue(created.UUID)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), plan.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("managed_database_id"), plan.ManagedDatabaseID)...)

	if err := waitForObject(ctx, []string{"pending"}, []string{"active"}, aclStatusRefresh(ctx, r.client, mdID, created.UUID)); err != nil {
		resp.Diagnostics.AddError("Error waiting for the ACL rule to be created", err.Error())
		return
	}

	plan.Status = types.StringValue("active")
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *managedDatabaseACLResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state managedDatabaseACLModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	acl, err := r.client.ManagedDatabases.GetACL(ctx, state.ManagedDatabaseID.ValueString(), state.ID.ValueString())
	if err != nil {
		if readGone(ctx, r.client, &resp.State, &resp.Diagnostics, err, "cubepath_managed_database_kafka") {
			return
		}
		resp.Diagnostics.AddError("Error reading ACL rule", err.Error())
		return
	}
	mapManagedDatabaseACL(&state, acl)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *managedDatabaseACLResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "Every attribute of an ACL rule forces a new one.")
}

func (r *managedDatabaseACLResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state managedDatabaseACLModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mdID, id := state.ManagedDatabaseID.ValueString(), state.ID.ValueString()

	err := r.client.ManagedDatabases.DeleteACL(ctx, mdID, id)
	accepted := err == nil              // a 409 is a delete that somebody else started
	if err != nil && !isConflict(err) { // 409: already being deleted
		if err = deleteGone(r.client, err, "cubepath_managed_database_kafka"); err == nil {
			return
		}
		resp.Diagnostics.AddError("Error deleting ACL rule", err.Error())
		return
	}

	err = waitForObject(ctx, []string{"deleting", "active", "pending"}, []string{"deleted"}, func() (string, error) {
		status, err := aclStatusRefresh(ctx, r.client, mdID, id)()
		if goneAfterDelete(r.client, err, accepted) {
			return "deleted", nil
		}
		return status, r.client.NotGone(err)
	})
	if err != nil {
		resp.Diagnostics.AddError("Error waiting for the ACL rule to be deleted", err.Error())
	}
}

func (r *managedDatabaseACLResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	mdID, id, err := splitImportID(req.ID, "managed_database_id/acl_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("managed_database_id"), mdID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func mapManagedDatabaseACL(state *managedDatabaseACLModel, acl *client.ManagedDatabaseACL) {
	state.ID = types.StringValue(acl.UUID)
	state.UserID = types.StringValue(acl.UserUUID)
	state.Role = types.StringValue(acl.Role)
	state.TopicPatternType = types.StringValue(acl.TopicPatternType)
	state.TopicPattern = types.StringValue(acl.TopicPattern)
	state.GroupPatternType = stringOrNull(acl.GroupPatternType)
	state.GroupPattern = stringOrNull(acl.GroupPattern)
	state.Status = types.StringValue(acl.Status)
}
