package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func unknownTopic(mdID, name string, partitions int64) managedDatabaseTopicModel {
	return managedDatabaseTopicModel{
		ID: types.StringUnknown(), ManagedDatabaseID: types.StringValue(mdID), Name: types.StringValue(name),
		Partitions: types.Int64Value(partitions), RetentionMs: types.Int64Null(), RetentionBytes: types.Int64Unknown(),
		CleanupPolicy: types.StringValue("delete"), MaxMessageBytes: types.Int64Null(),
		ReplicationFactor: types.Int64Unknown(), Status: types.StringUnknown(),
	}
}

func TestTopicLifecycle(t *testing.T) {
	ctx := context.Background()
	fake, c := newFakeKafkaAPI(t)
	r := &managedDatabaseTopicResource{client: c}
	sch := schemaOf(t, r)

	// Create: only what is configured is sent, and the state gets what the platform calculated
	plan := unknownTopic("md1", "orders", 6)
	plan.RetentionMs = types.Int64Value(86400000)
	createResp := &resource.CreateResponse{State: emptyState(sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, sch, plan)}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatal(createResp.Diagnostics)
	}
	var created managedDatabaseTopicModel
	createResp.State.Get(ctx, &created)
	if created.ID.ValueString() == "" || created.Status.ValueString() != "active" || created.ReplicationFactor.ValueInt64() != 1 ||
		created.RetentionBytes.ValueInt64() != 5368709120 || created.RetentionMs.ValueInt64() != 86400000 || !created.MaxMessageBytes.IsNull() {
		t.Fatalf("got %+v", created)
	}
	if got := fake.Requests()[0]; got != `POST /managed-databases/md1/topics {"cleanup_policy":"delete","name":"orders","partitions":6,"retention_ms":86400000}` {
		t.Errorf("create request: %s", got)
	}

	// Read finds it, and a topic that is gone leaves the state
	readResp := &resource.ReadResponse{State: stateOf(t, sch, created)}
	r.Read(ctx, resource.ReadRequest{State: stateOf(t, sch, created)}, readResp)
	if readResp.Diagnostics.HasError() || readResp.State.Raw.IsNull() {
		t.Fatalf("read: %v", readResp.Diagnostics)
	}

	// Update: more partitions, retention back to the default of the cluster
	next := created
	next.Partitions = types.Int64Value(12)
	next.RetentionMs = types.Int64Null()
	updResp := &resource.UpdateResponse{State: stateOf(t, sch, created)}
	r.Update(ctx, resource.UpdateRequest{Plan: planOf(t, sch, next), State: stateOf(t, sch, created)}, updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatal(updResp.Diagnostics)
	}
	patch := ""
	for _, q := range fake.Requests() {
		if strings.HasPrefix(q, "PATCH ") {
			patch = q
		}
	}
	if !strings.HasPrefix(patch, "PATCH /managed-databases/md1/topics/") || !strings.HasSuffix(patch, `{"partitions":12,"retention_ms":null}`) {
		t.Errorf("update request: %s", patch)
	}
	var updated managedDatabaseTopicModel
	updResp.State.Get(ctx, &updated)
	if updated.Partitions.ValueInt64() != 12 || !updated.RetentionMs.IsNull() || updated.Status.ValueString() != "active" {
		t.Fatalf("got %+v", updated)
	}

	// Delete waits until the topic is not listed
	delResp := &resource.DeleteResponse{State: stateOf(t, sch, updated)}
	r.Delete(ctx, resource.DeleteRequest{State: stateOf(t, sch, updated)}, delResp)
	if delResp.Diagnostics.HasError() || len(fake.topics) != 0 {
		t.Fatalf("delete: %v %v", delResp.Diagnostics, fake.topics)
	}
	gone := &resource.ReadResponse{State: stateOf(t, sch, updated)}
	r.Read(ctx, resource.ReadRequest{State: stateOf(t, sch, updated)}, gone)
	if !gone.State.Raw.IsNull() {
		t.Error("a deleted topic must leave the state")
	}
}

func TestTopicUpdateOnlySendsWhatChanged(t *testing.T) {
	state := managedDatabaseTopicModel{
		Partitions: types.Int64Value(6), RetentionMs: types.Int64Value(86400000), RetentionBytes: types.Int64Value(1 << 30),
		CleanupPolicy: types.StringValue("delete"), MaxMessageBytes: types.Int64Value(2000000),
	}
	cases := map[string]struct {
		edit    func(*managedDatabaseTopicModel)
		want    string
		changed bool
	}{
		"nothing": {func(*managedDatabaseTopicModel) {}, `{}`, false},
		"unknown retention bytes (omitted) is not sent": {
			func(m *managedDatabaseTopicModel) { m.RetentionBytes = types.Int64Unknown() }, `{}`, false},
		"partitions":        {func(m *managedDatabaseTopicModel) { m.Partitions = types.Int64Value(8) }, `{"partitions":8}`, true},
		"retention":         {func(m *managedDatabaseTopicModel) { m.RetentionMs = types.Int64Value(7200000) }, `{"retention_ms":7200000}`, true},
		"retention removed": {func(m *managedDatabaseTopicModel) { m.RetentionMs = types.Int64Null() }, `{"retention_ms":null}`, true},
		"both removed": {func(m *managedDatabaseTopicModel) {
			m.RetentionMs, m.MaxMessageBytes = types.Int64Null(), types.Int64Null()
		}, `{"max_message_bytes":null,"retention_ms":null}`, true},
		"policy": {func(m *managedDatabaseTopicModel) { m.CleanupPolicy = types.StringValue("compact,delete") }, `{"cleanup_policy":"compact,delete"}`, true},
		"bytes":  {func(m *managedDatabaseTopicModel) { m.RetentionBytes = types.Int64Value(1 << 20) }, `{"retention_bytes":1048576}`, true},
	}
	for label, tc := range cases {
		plan := state
		tc.edit(&plan)
		change, changed := buildTopicUpdate(plan, state)
		raw, err := json.Marshal(change)
		if err != nil || string(raw) != tc.want || changed != tc.changed {
			t.Errorf("%s: %s %v (%v), want %s %v", label, raw, changed, err, tc.want, tc.changed)
		}
	}
}

func TestPartitionsCannotBeLowered(t *testing.T) {
	if msg := partitionsDecrease(types.Int64Value(3), types.Int64Value(6)); !strings.Contains(msg, "6 partitions") || !strings.Contains(msg, "delete the topic") {
		t.Errorf("got %q", msg)
	}
	for _, ok := range [][2]types.Int64{
		{types.Int64Value(6), types.Int64Value(6)}, {types.Int64Value(8), types.Int64Value(6)},
		{types.Int64Unknown(), types.Int64Value(6)}, {types.Int64Value(3), types.Int64Null()},
	} {
		if msg := partitionsDecrease(ok[0], ok[1]); msg != "" {
			t.Errorf("%v -> %v must be allowed, got %q", ok[1], ok[0], msg)
		}
	}
}

func TestACLLifecycle(t *testing.T) {
	ctx := context.Background()
	fake, c := newFakeKafkaAPI(t)
	r := &managedDatabaseACLResource{client: c}
	sch := schemaOf(t, r)

	plan := managedDatabaseACLModel{
		ID: types.StringUnknown(), ManagedDatabaseID: types.StringValue("md1"), UserID: types.StringValue("u1"),
		Role: types.StringValue("consumer"), TopicPatternType: types.StringValue("prefixed"), TopicPattern: types.StringValue("orders."),
		GroupPatternType: types.StringValue("literal"), GroupPattern: types.StringValue("billing"), Status: types.StringUnknown(),
	}
	createResp := &resource.CreateResponse{State: emptyState(sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, sch, plan)}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatal(createResp.Diagnostics)
	}
	var created managedDatabaseACLModel
	createResp.State.Get(ctx, &created)
	if created.ID.ValueString() == "" || created.Status.ValueString() != "active" || created.GroupPattern.ValueString() != "billing" {
		t.Fatalf("got %+v", created)
	}
	want := `POST /managed-databases/md1/acls {"group_pattern":"billing","group_pattern_type":"literal","role":"consumer","topic_pattern":"orders.","topic_pattern_type":"prefixed","user_uuid":"u1"}`
	if got := fake.Requests()[0]; got != want {
		t.Errorf("create request: %s", got)
	}

	readResp := &resource.ReadResponse{State: stateOf(t, sch, created)}
	r.Read(ctx, resource.ReadRequest{State: stateOf(t, sch, created)}, readResp)
	var read managedDatabaseACLModel
	readResp.State.Get(ctx, &read)
	if readResp.Diagnostics.HasError() || read.Role.ValueString() != "consumer" || read.UserID.ValueString() != "u1" {
		t.Fatalf("read: %v %+v", readResp.Diagnostics, read)
	}

	// A rule without groups keeps them null (the API uses the topic's)
	bare := plan
	bare.GroupPatternType, bare.GroupPattern, bare.Role = types.StringNull(), types.StringNull(), types.StringValue("producer")
	createResp = &resource.CreateResponse{State: emptyState(sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, sch, bare)}, createResp)
	var producer managedDatabaseACLModel
	createResp.State.Get(ctx, &producer)
	if createResp.Diagnostics.HasError() || !producer.GroupPattern.IsNull() || !producer.GroupPatternType.IsNull() {
		t.Fatalf("got %v %+v", createResp.Diagnostics, producer)
	}

	delResp := &resource.DeleteResponse{State: stateOf(t, sch, created)}
	r.Delete(ctx, resource.DeleteRequest{State: stateOf(t, sch, created)}, delResp)
	if delResp.Diagnostics.HasError() || len(fake.acls) != 1 {
		t.Fatalf("delete: %v %v", delResp.Diagnostics, fake.acls)
	}
}
