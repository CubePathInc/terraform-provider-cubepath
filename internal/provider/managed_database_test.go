package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// fakeKafkaAPI is the part of the managed database API that holds topics, ACL rules and
// users, in memory. A new object is "pending" until the first read, which turns it "active"
// like the task that applies it would.
type fakeKafkaAPI struct {
	mu       sync.Mutex
	topics   map[string]map[string]any
	acls     map[string]map[string]any
	users    map[string]map[string]any
	requests []string
	counter  int
}

func newFakeKafkaAPI(t *testing.T) (*fakeKafkaAPI, *client.Client) {
	t.Helper()
	f := &fakeKafkaAPI{topics: map[string]map[string]any{}, acls: map[string]map[string]any{}, users: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeKafkaAPI) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fakeKafkaAPI) nextID(prefix string) string {
	f.counter++
	return fmt.Sprintf("%s%d", prefix, f.counter)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// list returns the live objects, activating the pending ones.
func list(objects map[string]map[string]any) []any {
	out := []any{}
	for _, o := range objects {
		if o["status"] == "deleting" {
			continue
		}
		o["status"] = "active"
		out = append(out, o)
	}
	return out
}

func (f *fakeKafkaAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	raw, _ := json.Marshal(body)
	f.requests = append(f.requests, fmt.Sprintf("%s %s %s", r.Method, r.URL.Path, raw))

	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/managed-databases/"), "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	kind := parts[1]
	var store map[string]map[string]any
	switch kind {
	case "topics":
		store = f.topics
	case "acls":
		store = f.acls
	case "users":
		store = f.users
	default:
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == http.MethodGet && len(parts) == 2:
		writeJSON(w, 200, list(store))
	case r.Method == http.MethodPost && len(parts) == 2:
		id := f.nextID(kind)
		obj := map[string]any{"uuid": id, "status": "pending"}
		switch kind {
		case "topics":
			obj["name"], obj["partitions"], obj["replication_factor"] = body["name"], body["partitions"], 1
			obj["retention_ms"], obj["max_message_bytes"], obj["source"] = body["retention_ms"], body["max_message_bytes"], "panel"
			obj["retention_bytes"] = float64(5368709120) // calculated by the platform when omitted
			if v, ok := body["retention_bytes"]; ok {
				obj["retention_bytes"] = v
			}
			obj["cleanup_policy"] = "delete"
			if v, ok := body["cleanup_policy"]; ok {
				obj["cleanup_policy"] = v
			}
		case "acls":
			for _, k := range []string{"user_uuid", "role", "topic_pattern_type", "topic_pattern", "group_pattern_type", "group_pattern"} {
				obj[k] = body[k]
			}
		case "users":
			obj["username"] = body["username"]
			obj["access_level"] = "write"
			if v, ok := body["access_level"]; ok {
				obj["access_level"] = v
			}
			obj["database_scope"] = body["database_scope"]
		}
		store[id] = obj
		resp := map[string]any{"detail": "ok", "uuid": id, "status": "pending", "name": obj["name"], "username": obj["username"]}
		if kind == "users" {
			resp["password"] = "generated-password"
		}
		writeJSON(w, 201, resp)
	case r.Method == http.MethodPatch && len(parts) == 3:
		obj, ok := store[parts[2]]
		if !ok {
			writeJSON(w, 404, map[string]any{"detail": "not found"})
			return
		}
		for k, v := range body {
			obj[k] = v
		}
		obj["status"] = "pending"
		writeJSON(w, 200, map[string]any{"detail": "ok", "uuid": parts[2], "status": "pending"})
	case r.Method == http.MethodDelete && len(parts) == 3:
		if _, ok := store[parts[2]]; !ok {
			writeJSON(w, 404, map[string]any{"detail": "not found"})
			return
		}
		delete(store, parts[2])
		writeJSON(w, 200, map[string]any{"detail": "ok", "uuid": parts[2], "status": "deleting"})
	default:
		http.NotFound(w, r)
	}
}

func schemaOf(t *testing.T, r resource.Resource) resource.SchemaResponse {
	t.Helper()
	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp
}

// emptyState is the state the framework hands to Create: null, with the type of the schema.
func emptyState(sch resource.SchemaResponse) tfsdk.State {
	return tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(sch.Schema.Type().TerraformType(context.Background()), nil)}
}

func planOf(t *testing.T, sch resource.SchemaResponse, model any) tfsdk.Plan {
	t.Helper()
	plan := tfsdk.Plan{Schema: sch.Schema}
	if diags := plan.Set(context.Background(), model); diags.HasError() {
		t.Fatal(diags)
	}
	return plan
}

func stateOf(t *testing.T, sch resource.SchemaResponse, model any) tfsdk.State {
	t.Helper()
	state := tfsdk.State{Schema: sch.Schema}
	if diags := state.Set(context.Background(), model); diags.HasError() {
		t.Fatal(diags)
	}
	return state
}

func TestUserAccessLifecycle(t *testing.T) {
	ctx := context.Background()
	fake, c := newFakeKafkaAPI(t)
	r := &managedDatabaseUserResource{client: c}
	sch := schemaOf(t, r)

	// Without level or scope nothing is sent (engines without levels refuse them) and the
	// state gets the level the API reports
	plain := managedDatabaseUserModel{
		ID: types.StringUnknown(), ManagedDatabaseID: types.StringValue("md1"), Username: types.StringValue("plain"),
		Password: types.StringUnknown(), AccessLevel: types.StringUnknown(), DatabaseScope: types.SetNull(types.StringType),
		Status: types.StringUnknown(),
	}
	createResp := &resource.CreateResponse{State: emptyState(sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, sch, plain)}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatal(createResp.Diagnostics)
	}
	if got := fake.Requests()[0]; got != `POST /managed-databases/md1/users {"username":"plain"}` {
		t.Errorf("create request: %s", got)
	}
	var got managedDatabaseUserModel
	createResp.State.Get(ctx, &got)
	if got.AccessLevel.ValueString() != "write" || !got.DatabaseScope.IsNull() || got.Password.ValueString() != "generated-password" {
		t.Fatalf("got %+v", got)
	}

	// A reader limited to two databases
	reader := plain
	reader.Username, reader.AccessLevel = types.StringValue("reader"), types.StringValue("read")
	reader.DatabaseScope = stringSetValue([]string{"app", "logs"})
	createResp = &resource.CreateResponse{State: emptyState(sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, sch, reader)}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatal(createResp.Diagnostics)
	}
	var created managedDatabaseUserModel
	createResp.State.Get(ctx, &created)
	if created.AccessLevel.ValueString() != "read" || len(created.DatabaseScope.Elements()) != 2 {
		t.Fatalf("got %+v", created)
	}

	// Raise the level and give the user every database again, in place
	next := created
	next.AccessLevel = types.StringValue("admin")
	next.DatabaseScope = types.SetNull(types.StringType)
	updResp := &resource.UpdateResponse{State: stateOf(t, sch, created)}
	r.Update(ctx, resource.UpdateRequest{Plan: planOf(t, sch, next), State: stateOf(t, sch, created)}, updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatal(updResp.Diagnostics)
	}
	reqs := fake.Requests()
	patch := ""
	for _, q := range reqs {
		if strings.HasPrefix(q, "PATCH ") {
			patch = q
		}
	}
	if !strings.HasSuffix(patch, `{"access_level":"admin","database_scope":null}`) {
		t.Errorf("update request: %s", patch)
	}
	var updated managedDatabaseUserModel
	updResp.State.Get(ctx, &updated)
	if updated.AccessLevel.ValueString() != "admin" || !updated.DatabaseScope.IsNull() || updated.Password.ValueString() != created.Password.ValueString() {
		t.Fatalf("got %+v", updated)
	}

	// An update that changes neither does not call the API
	before := len(fake.Requests())
	updResp = &resource.UpdateResponse{State: stateOf(t, sch, updated)}
	r.Update(ctx, resource.UpdateRequest{Plan: planOf(t, sch, updated), State: stateOf(t, sch, updated)}, updResp)
	for _, q := range fake.Requests()[before:] {
		if strings.HasPrefix(q, "PATCH ") {
			t.Errorf("unexpected change: %s", q)
		}
	}
}

func TestAllowedCIDRsKeepTheWrittenFormWhenTheAPIAgrees(t *testing.T) {
	ctx := context.Background()
	written := stringSetValue([]string{"203.0.113.7", "203.0.113.9/24", "2001:DB8::1"})
	api := []string{"203.0.113.7/32", "203.0.113.0/24", "2001:db8::1/128"}
	if got := allowedCIDRsFromAPI(written, api); !got.Equal(written) {
		t.Errorf("the same networks must keep what was written, got %v", got)
	}
	// Another network is what the API says
	if got := allowedCIDRsFromAPI(written, []string{"198.51.100.0/24"}); !got.Equal(stringSetValue([]string{"198.51.100.0/24"})) {
		t.Errorf("got %v", got)
	}
	// Nothing is open to any address
	if got := allowedCIDRsFromAPI(written, nil); !got.IsNull() {
		t.Errorf("got %v", got)
	}
	if got := allowedCIDRsFromAPI(types.SetUnknown(types.StringType), api); len(got.Elements()) != 3 {
		t.Errorf("got %v", got)
	}

	if !sameCIDRs(ctx, written, stringSetValue(api)) || sameCIDRs(ctx, written, stringSetValue(api[:2])) {
		t.Error("sameCIDRs compares the normalized networks")
	}
	if !sameCIDRs(ctx, types.SetNull(types.StringType), types.SetNull(types.StringType)) || sameCIDRs(ctx, written, types.SetNull(types.StringType)) {
		t.Error("null is open to any address, not an empty list")
	}
}

func TestManagedDatabaseStateMappingNewFields(t *testing.T) {
	hour := 4
	var state managedDatabaseResourceModel
	state.Config = types.MapNull(types.StringType)
	state.AllowedCIDRs = stringSetValue([]string{"203.0.113.7"})
	mapManagedDatabaseToState(&state, &client.ManagedDatabase{
		UUID: "md1", Engine: "clickhouse", Version: "26.8", Topology: "replicated", Replicas: 1, Status: "active",
		BackupEnabled: true, BackupHourUTC: &hour, BackupRetentionDays: 7, AllowedCIDRs: []string{"203.0.113.7/32"},
	})
	if state.BackupHourUTC.ValueInt64() != 4 || !state.BackupEnabled.ValueBool() {
		t.Errorf("got %+v", state)
	}
	if !state.AllowedCIDRs.Equal(stringSetValue([]string{"203.0.113.7"})) {
		t.Errorf("allowed_cidrs got %v", state.AllowedCIDRs)
	}
	mapManagedDatabaseToState(&state, &client.ManagedDatabase{UUID: "md1", Engine: "clickhouse"})
	if !state.AllowedCIDRs.IsNull() || !state.BackupHourUTC.IsNull() {
		t.Errorf("an open database has no allowed_cidrs: %+v", state)
	}
}

func TestManagedDatabaseStateMappingLists(t *testing.T) {
	var state managedDatabaseResourceModel
	state.Config = types.MapNull(types.StringType)
	mapManagedDatabaseToState(&state, &client.ManagedDatabase{
		UUID: "md1", Engine: "mysql", AllowedCIDRs: []string{"203.0.113.0/24"},
		AllowedCIDRLists:      []string{"l1", "l2"},
		AllowedCIDRsEffective: []string{"198.51.100.0/24", "203.0.113.0/24"},
	})
	if !state.AllowedCIDRLists.Equal(stringSetValue([]string{"l1", "l2"})) {
		t.Errorf("allowed_cidr_lists got %v", state.AllowedCIDRLists)
	}
	if !state.AllowedCIDRsEff.Equal(stringSetValue([]string{"198.51.100.0/24", "203.0.113.0/24"})) {
		t.Errorf("allowed_cidrs_effective got %v", state.AllowedCIDRsEff)
	}
	mapManagedDatabaseToState(&state, &client.ManagedDatabase{UUID: "md1", Engine: "mysql", AllowedCIDRLists: []string{}})
	if !state.AllowedCIDRLists.IsNull() || !state.AllowedCIDRsEff.IsNull() {
		t.Errorf("an open database has no lists and no effective set: %+v", state)
	}
}

func TestUpdateRequestSendsListsAndNulls(t *testing.T) {
	cases := []struct {
		name string
		req  client.UpdateManagedDatabaseRequest
		want string
	}{
		{"lists", client.UpdateManagedDatabaseRequest{AllowedCIDRLists: []string{"l1"}}, `{"allowed_cidr_lists":["l1"]}`},
		{"clear lists", client.UpdateManagedDatabaseRequest{ClearAllowedCIDRLists: true}, `{"allowed_cidr_lists":null}`},
		{"clear typed only", client.UpdateManagedDatabaseRequest{OpenToAnyAddress: true, AllowedCIDRLists: []string{"l1"}}, `{"allowed_cidr_lists":["l1"],"allowed_cidrs":null}`},
		{"untouched", client.UpdateManagedDatabaseRequest{}, `{}`},
	}
	for _, c := range cases {
		b, err := json.Marshal(c.req)
		if err != nil || string(b) != c.want {
			t.Errorf("%s: got %s (%v), want %s", c.name, b, err, c.want)
		}
	}
}

func TestManagedDatabaseValidators(t *testing.T) {
	ctx := context.Background()
	// replicas: only 1 or 3 exist
	for n, valid := range map[int64]bool{1: true, 2: false, 3: true, 4: false} {
		var resp validator.Int64Response
		Int64OneOf(1, 3).ValidateInt64(ctx, validator.Int64Request{ConfigValue: types.Int64Value(n)}, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("replicas %d: valid = %v", n, valid)
		}
	}
	// allowed_cidrs takes the 256 networks the API accepts, read from the schema the plan uses
	cidrs := schemaOf(t, NewManagedDatabaseResource()).Schema.Attributes["allowed_cidrs"].(schema.SetAttribute).Validators
	for n, valid := range map[int]bool{0: false, 1: true, 32: true, 33: true, 256: true, 257: false} {
		values := make([]string, n)
		for i := range values {
			values[i] = fmt.Sprintf("203.0.%d.%d", i/256, i%256)
		}
		var resp validator.SetResponse
		for _, v := range cidrs {
			v.ValidateSet(ctx, validator.SetRequest{ConfigValue: stringSetValue(values)}, &resp)
		}
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("%d networks: valid = %v", n, valid)
		}
	}
}

func TestACLRoleDescriptionSaysWhatAdminDoes(t *testing.T) {
	desc := schemaOf(t, NewManagedDatabaseACLResource()).Schema.Attributes["role"].GetDescription()
	if strings.Contains(desc, "also creates") {
		t.Fatalf("the admin role does not create topics: %s", desc)
	}
	for _, want := range []string{"does not create, change or delete topics", "prefixed"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("role description lacks %q: %s", want, desc)
		}
	}
}

func TestDatabaseResourceDescriptionNamesTheEnginesWithDatabases(t *testing.T) {
	desc := schemaOf(t, NewManagedDatabaseDatabaseResource()).Schema.Description
	want := "MySQL, PostgreSQL or ClickHouse managed database. Not available on Valkey or Kafka"
	if !strings.Contains(desc, want) {
		t.Fatalf("description lacks %q: %s", want, desc)
	}
}
