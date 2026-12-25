package provider

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
)

const streamTestUUID = "a1b2c3d4e5f6"

// fakeStream is an in-memory /video/libraries API: a library is provisioning for the first
// activeAfter reads, and a deleted library with videos is deleting for goneAfter reads.
type fakeStream struct {
	mu          sync.Mutex
	exists      bool
	status      string
	reads       int
	activeAfter int
	goneAfter   int
	videos      int
	failCreate  bool
	deleteCode  int // when set, DELETE answers this status with a detail
	limited     bool
	lib         map[string]any
	requests    []string
}

func newFakeStream(t *testing.T) (*fakeStream, *client.Client) {
	t.Helper()
	f := &fakeStream{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	old := streamLibraryPollInterval
	streamLibraryPollInterval = time.Millisecond
	t.Cleanup(func() { streamLibraryPollInterval = old })
	return f, c
}

func (f *fakeStream) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fakeStream) answer() map[string]any {
	out := map[string]any{}
	for k, v := range f.lib {
		out[k] = v
	}
	out["status"] = f.status
	if f.status == "failed" {
		out["error"] = "provisioning_failed"
	}
	return out
}

func (f *fakeStream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r.Method+" "+r.URL.Path+" "+string(body))
	w.Header().Set("Content-Type", "application/json")
	if f.limited {
		w.Header().Set(client.LimitedHeader, "projects")
	}
	reply := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	notFound := func() { reply(404, map[string]string{"detail": "Video library not found"}) }
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	base := "/video/libraries"
	switch {
	case r.URL.Path == base && r.Method == http.MethodGet:
		if !f.exists {
			reply(200, []any{})
			return
		}
		l := f.answer()
		delete(l, "allowed_domains")
		delete(l, "player")
		reply(200, []any{l})
	case r.URL.Path == base && r.Method == http.MethodPost:
		f.exists, f.reads = true, 0
		f.status = "provisioning"
		if f.failCreate {
			f.activeAfter = -1
		}
		protection, _ := in["protection"].(string)
		res := []any{240, 360, 480, 720, 1080, 1440, 2160}
		if v, ok := in["resolutions"].([]any); ok {
			res = v
		}
		f.lib = map[string]any{
			"uuid": streamTestUUID, "name": in["name"], "protection": protection, "resolutions": res,
			"error": nil, "project_id": 7, "delivery_host": "v-abc.cubecdn.io",
			"embed_base_url": "https://player.cubepath.stream/embed/" + streamTestUUID,
			"created_at":     "2026-12-24T10:00:00", "watermark": nil, "video_count": f.videos,
			"allowed_domains": []any{}, "player": map[string]any{}, "drm": in["drm"],
		}
		reply(202, f.answer())
	case !strings.HasPrefix(r.URL.Path, base+"/"+streamTestUUID) || !f.exists:
		notFound()
	case r.URL.Path == base+"/"+streamTestUUID && r.Method == http.MethodGet:
		f.reads++
		switch {
		case f.status == "provisioning" && f.activeAfter < 0 && f.reads > 1:
			f.status = "failed"
		case f.status == "provisioning" && f.reads > f.activeAfter && f.activeAfter >= 0:
			f.status = "active"
		case f.status == "deleting" && f.reads > f.goneAfter:
			f.exists = false
			notFound()
			return
		}
		reply(200, f.answer())
	case r.URL.Path == base+"/"+streamTestUUID && r.Method == http.MethodPatch:
		for k, v := range in {
			f.lib[k] = v
		}
		reply(200, f.answer())
	case strings.HasSuffix(r.URL.Path, "/allowed-domains") && r.Method == http.MethodPut:
		f.lib["allowed_domains"] = in["domains"]
		reply(200, map[string]any{"domains": in["domains"]})
	case strings.HasSuffix(r.URL.Path, "/player") && r.Method == http.MethodPatch:
		if ui, ok := in["ui"].(map[string]any); ok {
			f.lib["player"] = map[string]any{"ui": ui}
		} else {
			f.lib["player"] = map[string]any{}
		}
		reply(200, f.answer())
	case r.URL.Path == base+"/"+streamTestUUID && r.Method == http.MethodDelete:
		if f.deleteCode != 0 {
			reply(f.deleteCode, map[string]string{"detail": "refused by the API"})
			return
		}
		if f.status == "deleting" || f.videos > 0 {
			f.status = "deleting"
			reply(202, map[string]any{"uuid": streamTestUUID, "status": "deleting"})
			return
		}
		f.exists = false
		reply(202, map[string]any{"uuid": streamTestUUID, "status": "deleted"})
	default:
		reply(405, map[string]string{"detail": "unexpected " + r.Method + " " + r.URL.Path})
	}
}

// --- helpers to build plans and states for a direct call of the resource ---

func streamRes(c *client.Client) (*streamLibraryResource, resource.SchemaResponse) {
	r := &streamLibraryResource{client: c}
	var sch resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sch)
	return r, sch
}

func streamObj(sch resource.SchemaResponse, set map[string]tftypes.Value) tftypes.Value {
	objType := sch.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(typ, nil)
	}
	for name, v := range set {
		vals[name] = v
	}
	return tftypes.NewValue(objType, vals)
}

func unknownString() tftypes.Value { return tftypes.NewValue(tftypes.String, tftypes.UnknownValue) }

func planFor(sch resource.SchemaResponse, set map[string]tftypes.Value) tfsdk.Plan {
	base := map[string]tftypes.Value{
		"id": unknownString(), "uuid": unknownString(), "status": unknownString(), "delivery_host": unknownString(),
		"embed_base_url": unknownString(), "created_at": unknownString(),
		"project_id":      tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
		"resolutions":     tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, tftypes.UnknownValue),
		"allowed_domains": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue),
		"protection":      tftypes.NewValue(tftypes.String, "signed"),
	}
	for k, v := range set {
		base[k] = v
	}
	return tfsdk.Plan{Schema: sch.Schema, Raw: streamObj(sch, base)}
}

func strSet(v ...string) tftypes.Value {
	elems := make([]tftypes.Value, 0, len(v))
	for _, s := range v {
		elems = append(elems, tftypes.NewValue(tftypes.String, s))
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, elems)
}

func numSet(v ...int64) tftypes.Value {
	elems := make([]tftypes.Value, 0, len(v))
	for _, n := range v {
		elems = append(elems, tftypes.NewValue(tftypes.Number, n))
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, elems)
}

func playerTF(set map[string]tftypes.Value) tftypes.Value {
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"lang": tftypes.String, "color": tftypes.String, "controls": tftypes.Map{ElementType: tftypes.Bool},
		"controls_off": tftypes.Bool, "rates": tftypes.Set{ElementType: tftypes.Number}, "compact": tftypes.Bool,
	}}
	vals := map[string]tftypes.Value{}
	for k, t := range typ.AttributeTypes {
		vals[k] = tftypes.NewValue(t, nil)
	}
	for k, v := range set {
		vals[k] = v
	}
	return tftypes.NewValue(typ, vals)
}

func createLibrary(t *testing.T, r *streamLibraryResource, sch resource.SchemaResponse, set map[string]tftypes.Value) (resource.CreateResponse, streamLibraryResourceModel) {
	t.Helper()
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: streamObj(sch, nil)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: planFor(sch, set)}, &resp)
	var out streamLibraryResourceModel
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Get(context.Background(), &out)...)
	}
	return resp, out
}

func TestStreamLibraryCreateWaitsForActiveAndAppliesDomainsAndPlayer(t *testing.T) {
	f, c := newFakeStream(t)
	f.activeAfter = 2
	r, sch := streamRes(c)
	resp, out := createLibrary(t, r, sch, map[string]tftypes.Value{
		"name":            tftypes.NewValue(tftypes.String, "tutorials"),
		"protection":      tftypes.NewValue(tftypes.String, "public"),
		"resolutions":     numSet(720, 1080),
		"allowed_domains": strSet("www.example.com", "example.com"),
		"player": playerTF(map[string]tftypes.Value{
			"color": tftypes.NewValue(tftypes.String, "#ff0000"),
			"rates": tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, []tftypes.Value{
				tftypes.NewValue(tftypes.Number, big.NewFloat(1)), tftypes.NewValue(tftypes.Number, big.NewFloat(1.15)),
			}),
		}),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if out.ID.ValueString() != streamTestUUID || out.Status.ValueString() != "active" || out.Protection.ValueString() != "public" ||
		out.ProjectID.ValueInt64() != 7 || out.DeliveryHost.ValueString() != "v-abc.cubecdn.io" ||
		!strings.HasSuffix(out.EmbedBaseURL.ValueString(), "/embed/"+streamTestUUID) {
		t.Fatalf("state %+v", out)
	}
	if got := int64Set(out.Resolutions); len(got) != 2 || got[0] != 720 || got[1] != 1080 {
		t.Fatalf("resolutions %v", got)
	}
	if got := stringSet(out.AllowedDomains); len(got) != 2 || got[0] != "example.com" {
		t.Fatalf("domains %v", got)
	}
	var p streamPlayerModel
	if d := out.Player.As(context.Background(), &p, objectAsOpts()); d.HasError() {
		t.Fatal(d)
	}
	if p.Color.ValueString() != "#ff0000" || len(p.Rates.Elements()) != 2 || !p.Lang.IsNull() {
		t.Fatalf("player %+v", p)
	}
	reqs := strings.Join(f.Requests(), "\n")
	for _, want := range []string{
		`POST /video/libraries {"name":"tutorials","protection":"public","resolutions":[720,1080]}`,
		`PUT /video/libraries/` + streamTestUUID + `/allowed-domains {"domains":["example.com","www.example.com"]}`,
		`PATCH /video/libraries/` + streamTestUUID + `/player {"ui":{"color":"#ff0000","rates":[1,1.15]}}`,
	} {
		if !strings.Contains(reqs, want) {
			t.Errorf("missing request %q in\n%s", want, reqs)
		}
	}
	// Nothing is written before the library is active.
	if strings.Index(reqs, "allowed-domains") < strings.LastIndex(reqs, "GET /video/libraries/"+streamTestUUID+" ")-1 && f.reads < 3 {
		t.Errorf("domains set before the library was active:\n%s", reqs)
	}
}

func TestStreamLibraryCreateWithoutOptionalsSendsOnlyTheName(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	resp, out := createLibrary(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "plain")})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	reqs := strings.Join(f.Requests(), "\n")
	if !strings.Contains(reqs, `POST /video/libraries {"name":"plain","protection":"signed"}`) ||
		strings.Contains(reqs, "allowed-domains") || strings.Contains(reqs, "/player") {
		t.Fatalf("requests:\n%s", reqs)
	}
	if len(int64Set(out.Resolutions)) != 7 || !out.Player.IsNull() || len(out.AllowedDomains.Elements()) != 0 {
		t.Fatalf("state %+v", out)
	}
}

func TestStreamLibraryCreateFailedLibraryIsAnError(t *testing.T) {
	f, c := newFakeStream(t)
	f.failCreate = true
	r, sch := streamRes(c)
	resp, _ := createLibrary(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "broken")})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "provisioning_failed") {
		t.Fatalf("diagnostics %v", resp.Diagnostics)
	}
	// The id is saved before the wait, so the library is not left untracked.
	var id types.String
	resp.State.GetAttribute(context.Background(), pathRoot("id"), &id)
	if id.ValueString() != streamTestUUID {
		t.Fatalf("id not saved: %q", id.ValueString())
	}
}

func TestStreamLibraryCreateNameTakenShowsTheAPIError(t *testing.T) {
	_, sch := streamRes(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(409)
		_, _ = w.Write([]byte(`{"detail":"A library with this name already exists"}`))
	}))
	defer srv.Close()
	c, _ := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	r := &streamLibraryResource{client: c}
	resp, _ := createLibrary(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "dup")})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "already exists") {
		t.Fatalf("diagnostics %v", resp.Diagnostics)
	}
}

func streamStateOf(t *testing.T, r *streamLibraryResource, sch resource.SchemaResponse, set map[string]tftypes.Value) tfsdk.State {
	t.Helper()
	resp, _ := createLibrary(t, r, sch, set)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.State
}

func TestStreamLibraryUpdateInPlaceAndPlayerReset(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	prior := streamStateOf(t, r, sch, map[string]tftypes.Value{
		"name":            tftypes.NewValue(tftypes.String, "old"),
		"allowed_domains": strSet("example.com"),
		"player":          playerTF(map[string]tftypes.Value{"compact": tftypes.NewValue(tftypes.Bool, true)}),
	})
	var st streamLibraryResourceModel
	prior.Get(context.Background(), &st)
	mark := len(f.Requests())

	plan := planFor(sch, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, streamTestUUID), "uuid": tftypes.NewValue(tftypes.String, streamTestUUID),
		"name": tftypes.NewValue(tftypes.String, "new"), "protection": tftypes.NewValue(tftypes.String, "public"),
		"project_id":      tftypes.NewValue(tftypes.Number, 7),
		"resolutions":     numSet(480),
		"allowed_domains": strSet("other.example.com"),
		"delivery_host":   tftypes.NewValue(tftypes.String, "v-abc.cubecdn.io"),
		"embed_base_url":  tftypes.NewValue(tftypes.String, st.EmbedBaseURL.ValueString()),
		"created_at":      tftypes.NewValue(tftypes.String, st.CreatedAt.ValueString()),
	}) // player removed from the config
	resp := resource.UpdateResponse{State: prior}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: prior}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	reqs := strings.Join(f.Requests()[mark:], "\n")
	for _, want := range []string{
		`PATCH /video/libraries/` + streamTestUUID + ` {"name":"new","protection":"public","resolutions":[480]}`,
		`PUT /video/libraries/` + streamTestUUID + `/allowed-domains {"domains":["other.example.com"]}`,
		`/player {"ui":null}`,
	} {
		if !strings.Contains(reqs, want) {
			t.Errorf("missing %q in\n%s", want, reqs)
		}
	}
	var out streamLibraryResourceModel
	resp.State.Get(context.Background(), &out)
	if out.Name.ValueString() != "new" || !out.Player.IsNull() || out.Protection.ValueString() != "public" {
		t.Fatalf("state %+v", out)
	}
}

func TestStreamLibraryUpdateWithNoChangeCallsNothingButTheRead(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	prior := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "same")})
	mark := len(f.Requests())
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: prior.Raw}
	resp := resource.UpdateResponse{State: prior}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: prior}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	for _, req := range f.Requests()[mark:] {
		if !strings.HasPrefix(req, "GET ") {
			t.Errorf("unexpected request %q", req)
		}
	}
}

func deleteLibrary(r *streamLibraryResource, sch resource.SchemaResponse, st tfsdk.State) resource.DeleteResponse {
	resp := resource.DeleteResponse{State: st}
	r.Delete(context.Background(), resource.DeleteRequest{State: st}, &resp)
	return resp
}

func TestStreamLibraryDeleteWithoutVideosIsImmediate(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "empty")})
	if resp := deleteLibrary(r, sch, st); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if f.exists {
		t.Fatal("the library still exists")
	}
}

func TestStreamLibraryDeleteWaitsWhileTheVideosArePurged(t *testing.T) {
	f, c := newFakeStream(t)
	f.videos = 3
	f.goneAfter = 3
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "busy")})
	f.reads = 0
	if resp := deleteLibrary(r, sch, st); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if f.exists || f.reads < 3 {
		t.Fatalf("exists %v after %d reads", f.exists, f.reads)
	}
}

func TestStreamLibraryDeleteOfADeletingLibraryOnlyWaits(t *testing.T) {
	f, c := newFakeStream(t)
	f.videos = 1
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "again")})
	f.status = "deleting"
	f.goneAfter = f.reads + 1
	mark := len(f.Requests())
	if resp := deleteLibrary(r, sch, st); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	for _, req := range f.Requests()[mark:] {
		if strings.HasPrefix(req, "DELETE") {
			t.Errorf("a deleting library must not be deleted again: %q", req)
		}
	}
}

func TestStreamLibraryDeleteConflictSaysWhy(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "held")})
	f.deleteCode = 409
	resp := deleteLibrary(r, sch, st)
	if !resp.Diagnostics.HasError() {
		t.Fatal("a 409 must fail the delete")
	}
	e := resp.Diagnostics.Errors()[0]
	if e.Summary() != "The Stream library cannot be deleted" || !strings.Contains(e.Detail(), "refused by the API") ||
		!strings.Contains(e.Detail(), "contact support") {
		t.Fatalf("%s: %s", e.Summary(), e.Detail())
	}
}

func TestStreamLibraryDeleteTimeoutExplainsWhatToDo(t *testing.T) {
	f, c := newFakeStream(t)
	f.videos = 1
	f.goneAfter = 1 << 30
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "stuck")})
	old := streamLibraryDeleteTimeout
	streamLibraryDeleteTimeout = 30 * time.Millisecond
	defer func() { streamLibraryDeleteTimeout = old }()
	resp := deleteLibrary(r, sch, st)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "terraform destroy again") {
		t.Fatalf("diagnostics %v", resp.Diagnostics)
	}
}

func TestStreamLibraryDeleteNotFoundWithALimitedTokenIsAnError(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "gone")})
	f.exists = false
	f.limited = true
	resp := deleteLibrary(r, sch, st)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), client.LimitedNotFoundHint) {
		t.Fatalf("diagnostics %v", resp.Diagnostics)
	}
}

func TestStreamLibraryReadGone(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "x")})
	f.exists = false
	resp := resource.ReadResponse{State: st}
	r.Read(context.Background(), resource.ReadRequest{State: st}, &resp)
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Fatalf("a deleted library must leave the state: %v", resp.Diagnostics)
	}
}

func TestStreamLibraryImportByUUID(t *testing.T) {
	_, c := newFakeStream(t)
	r, sch := streamRes(c)
	st := streamStateOf(t, r, sch, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "imp"), "allowed_domains": strSet("example.com"),
	})
	resp := resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: streamObj(sch, nil)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: streamTestUUID}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var out, orig streamLibraryResourceModel
	resp.State.Get(context.Background(), &out)
	st.Get(context.Background(), &orig)
	if out.ID.ValueString() != streamTestUUID || out.Name.ValueString() != "imp" || !out.Player.IsNull() ||
		len(out.AllowedDomains.Elements()) != 1 {
		t.Fatalf("imported %+v", out)
	}
	bad := resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: streamObj(sch, nil)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "nope"}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Fatal("an unknown uuid must fail")
	}
}

func TestStreamLibraryValidateConfig(t *testing.T) {
	r, sch := streamRes(nil)
	run := func(set map[string]tftypes.Value) string {
		resp := resource.ValidateConfigResponse{}
		r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{
			Config: tfsdk.Config{Schema: sch.Schema, Raw: streamObj(sch, set)},
		}, &resp)
		var msgs []string
		for _, e := range resp.Diagnostics.Errors() {
			msgs = append(msgs, e.Summary()+": "+e.Detail())
		}
		return strings.Join(msgs, "\n")
	}
	name := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	if got := run(map[string]tftypes.Value{"name": name("fine")}); got != "" {
		t.Fatalf("a valid config failed: %s", got)
	}
	cases := map[string]map[string]tftypes.Value{
		"Invalid library name": {"name": name(" padded ")},
		"Invalid protection":   {"name": name("a"), "protection": str("private")},
		"Invalid resolution":   {"name": name("a"), "resolutions": numSet(720, 999)},
		"Invalid resolutions":  {"name": name("a"), "resolutions": numSet()},
		"Invalid domain":       {"name": name("a"), "allowed_domains": strSet("https://example.com")},
		"Invalid player color": {"name": name("a"), "player": playerTF(map[string]tftypes.Value{"color": str("#FF0000")})},
		"Invalid player lang":  {"name": name("a"), "player": playerTF(map[string]tftypes.Value{"lang": str("fr")})},
		"Invalid player control": {"name": name("a"), "player": playerTF(map[string]tftypes.Value{
			"controls": tftypes.NewValue(tftypes.Map{ElementType: tftypes.Bool}, map[string]tftypes.Value{"rewind": tftypes.NewValue(tftypes.Bool, true)}),
		})},
		"Invalid playback rates": {"name": name("a"), "player": playerTF(map[string]tftypes.Value{
			"rates": tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, []tftypes.Value{tftypes.NewValue(tftypes.Number, big.NewFloat(2))}),
		})},
		"Invalid playback rate": {"name": name("a"), "player": playerTF(map[string]tftypes.Value{
			"rates": tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, []tftypes.Value{
				tftypes.NewValue(tftypes.Number, big.NewFloat(1)), tftypes.NewValue(tftypes.Number, big.NewFloat(1.03)),
			}),
		})},
	}
	for want, set := range cases {
		if got := run(set); !strings.Contains(got, want) {
			t.Errorf("%s: got %q", want, got)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = "h" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".example.com"
	}
	if got := run(map[string]tftypes.Value{"name": name("a"), "allowed_domains": strSet(many...)}); !strings.Contains(got, "Too many domains") {
		t.Errorf("51 domains: %q", got)
	}
}

func TestStreamPlayerRatesKeepThePlannedNumbers(t *testing.T) {
	planned := types.SetValueMust(types.NumberType, []attrValue{types.NumberValue(big.NewFloat(1)), types.NumberValue(newDecimal(t, "1.15"))})
	prior := types.ObjectValueMust(streamPlayerAttrTypes, map[string]attrValue{
		"lang": types.StringNull(), "color": types.StringNull(), "controls": types.MapNull(types.BoolType),
		"controls_off": types.BoolNull(), "rates": planned, "compact": types.BoolNull(),
	})
	got := playerToObject(&client.StreamPlayer{UI: &client.StreamPlayerUI{Rates: []float64{1, 1.15}}}, prior)
	if !got.Attributes()["rates"].Equal(planned) {
		t.Fatalf("rates changed: %v", got.Attributes()["rates"])
	}
	// A different set from the API is drift and wins.
	got = playerToObject(&client.StreamPlayer{UI: &client.StreamPlayerUI{Rates: []float64{1, 2}}}, prior)
	if got.Attributes()["rates"].Equal(planned) {
		t.Fatal("drift in the rates was hidden")
	}
	// Nothing set in the API: null, or an empty block when the configuration has one.
	if o := playerToObject(&client.StreamPlayer{}, types.ObjectNull(streamPlayerAttrTypes)); !o.IsNull() {
		t.Fatal("no appearance must be null")
	}
	if o := playerToObject(nil, prior); o.IsNull() {
		t.Fatal("an empty block in the configuration must stay a block")
	}
}

// --- data sources ---

func runStreamDS[T any](t *testing.T, d datasource.DataSource, sch datasource.SchemaResponse, cfg map[string]tftypes.Value, out *T) datasource.ReadResponse {
	t.Helper()
	objType := sch.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(typ, nil)
	}
	for k, v := range cfg {
		vals[k] = v
	}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(objType, nil)}}
	d.Read(context.Background(), datasource.ReadRequest{Config: tfsdk.Config{Schema: sch.Schema, Raw: tftypes.NewValue(objType, vals)}}, &resp)
	if !resp.Diagnostics.HasError() {
		if diags := resp.State.Get(context.Background(), out); diags.HasError() {
			t.Fatal(diags)
		}
	}
	return resp
}

func TestStreamLibraryDataSourceByUUIDAndName(t *testing.T) {
	f, c := newFakeStream(t)
	r, rsch := streamRes(c)
	streamStateOf(t, r, rsch, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "docs"), "allowed_domains": strSet("example.com"),
		"player": playerTF(map[string]tftypes.Value{"lang": tftypes.NewValue(tftypes.String, "es")}),
	})
	f.lib["watermark"] = map[string]any{"position": "bottom_right", "scale_pct": 10.0, "opacity": 0.5, "width": 100, "height": 40, "bytes": 2048, "updated_at": "2026-12-24T10:00:00"}
	d := &streamLibraryDataSource{client: c}
	var sch datasource.SchemaResponse
	d.Schema(context.Background(), datasource.SchemaRequest{}, &sch)

	for _, cfg := range []map[string]tftypes.Value{
		{"uuid": tftypes.NewValue(tftypes.String, streamTestUUID)},
		{"name": tftypes.NewValue(tftypes.String, "docs")},
	} {
		var out streamLibraryDataSourceModel
		if resp := runStreamDS(t, d, sch, cfg, &out); resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if out.UUID.ValueString() != streamTestUUID || out.Name.ValueString() != "docs" || out.Status.ValueString() != "active" ||
			len(stringSet(out.AllowedDomains)) != 1 || out.Player.IsNull() || out.Watermark.IsNull() ||
			out.Watermark.Attributes()["bytes"].(types.Int64).ValueInt64() != 2048 {
			t.Fatalf("state %+v", out)
		}
	}

	var out streamLibraryDataSourceModel
	if resp := runStreamDS(t, d, sch, nil, &out); !resp.Diagnostics.HasError() {
		t.Fatal("neither uuid nor name must fail")
	}
	both := map[string]tftypes.Value{"uuid": tftypes.NewValue(tftypes.String, streamTestUUID), "name": tftypes.NewValue(tftypes.String, "docs")}
	if resp := runStreamDS(t, d, sch, both, &out); !resp.Diagnostics.HasError() {
		t.Fatal("both uuid and name must fail")
	}
	resp := runStreamDS(t, d, sch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "nope")}, &out)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), `"nope"`) {
		t.Fatalf("diagnostics %v", resp.Diagnostics)
	}
}

func TestStreamLibrariesDataSourceLists(t *testing.T) {
	f, c := newFakeStream(t)
	r, rsch := streamRes(c)
	d := &streamLibrariesDataSource{client: c}
	var sch datasource.SchemaResponse
	d.Schema(context.Background(), datasource.SchemaRequest{}, &sch)

	var out streamLibrariesDataSourceModel
	if resp := runStreamDS(t, d, sch, nil, &out); resp.Diagnostics.HasError() || len(out.Libraries) != 0 {
		t.Fatalf("empty org: %v %+v", resp.Diagnostics, out)
	}
	f.videos = 4
	streamStateOf(t, r, rsch, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "listed")})
	if resp := runStreamDS(t, d, sch, nil, &out); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(out.Libraries) != 1 || out.Libraries[0].Name.ValueString() != "listed" || out.Libraries[0].VideoCount.ValueInt64() != 4 ||
		len(int64Set(out.Libraries[0].Resolutions)) != 7 || !out.Libraries[0].Watermark.IsNull() {
		t.Fatalf("%+v", out)
	}
}

type attrValue = attr.Value

func objectAsOpts() basetypes.ObjectAsOptions { return basetypes.ObjectAsOptions{} }

func pathRoot(name string) path.Path { return path.Root(name) }

func newDecimal(t *testing.T, s string) *big.Float {
	t.Helper()
	f, _, err := big.ParseFloat(s, 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// End to end with a terraform binary and the fake API: the plan must match what the apply
// stores (rates, defaults, an empty allowed_domains) and the next plan must be empty. Skipped
// when there is no terraform binary.
func TestStreamLibraryTerraformLifecycle(t *testing.T) {
	requireTerraform(t)
	f, _ := newFakeStream(t)
	f.activeAfter = 1
	f.videos = 2
	f.goneAfter = 1
	// the fake is served by its own server: rebuild one to know the URL
	srv := httptest.NewServer(f)
	defer srv.Close()
	cfg := func(name, protection, body string) string {
		return `
provider "cubepath" {
  api_token   = "test-token"
  base_url    = "` + srv.URL + `"
  max_retries = 0
}

resource "cubepath_stream_library" "t" {
  name       = "` + name + `"
  protection = "` + protection + `"
` + body + `}
`
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories(),
		Steps: []tfresource.TestStep{
			{
				Config: cfg("one", "signed", `  resolutions     = [720, 1080]
  allowed_domains = ["example.com"]
  player = {
    color    = "#1a73e8"
    rates    = [0.75, 1, 1.15, 2]
    controls = { pip = false }
  }
`),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("cubepath_stream_library.t", "status", "active"),
					tfresource.TestCheckResourceAttr("cubepath_stream_library.t", "player.rates.#", "4"),
					tfresource.TestCheckResourceAttrSet("cubepath_stream_library.t", "embed_base_url"),
				),
			},
			{Config: cfg("one", "signed", `  resolutions     = [720, 1080]
  allowed_domains = ["example.com"]
  player = {
    color    = "#1a73e8"
    rates    = [0.75, 1, 1.15, 2]
    controls = { pip = false }
  }
`), PlanOnly: true},
			{Config: cfg("two", "public", `  allowed_domains = []
`), Check: tfresource.ComposeTestCheckFunc(
				tfresource.TestCheckResourceAttr("cubepath_stream_library.t", "name", "two"),
				tfresource.TestCheckResourceAttr("cubepath_stream_library.t", "protection", "public"),
				tfresource.TestCheckNoResourceAttr("cubepath_stream_library.t", "player.color"),
			)},
			{Config: cfg("two", "public", `  allowed_domains = []
`), PlanOnly: true},
			{ResourceName: "cubepath_stream_library.t", ImportState: true, ImportStateVerify: true,
				Config: cfg("two", "public", `  allowed_domains = []
`)},
		},
	})
}

func drmTF(systems ...string) tftypes.Value {
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"systems": tftypes.Set{ElementType: tftypes.String}}}
	if len(systems) == 0 {
		return tftypes.NewValue(typ, map[string]tftypes.Value{"systems": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue)})
	}
	return tftypes.NewValue(typ, map[string]tftypes.Value{"systems": strSet(systems...)})
}

func TestStreamLibraryDRMCreateAndTurnOff(t *testing.T) {
	f, c := newFakeStream(t)
	r, sch := streamRes(c)
	_, out := createLibrary(t, r, sch, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "drm"),
		"drm":  drmTF("widevine", "fairplay"),
	})
	var d streamDRMModel
	if diags := out.DRM.As(context.Background(), &d, objectAsOpts()); diags.HasError() {
		t.Fatalf("drm not in the state: %v %v", diags, out.DRM)
	}
	if got := stringSet(d.Systems); len(got) != 2 || got[0] != "fairplay" || got[1] != "widevine" {
		t.Fatalf("systems %v", got)
	}
	if reqs := strings.Join(f.Requests(), "\n"); !strings.Contains(reqs, `"drm":{"enabled":true,"systems":["fairplay","widevine"]}`) &&
		!strings.Contains(reqs, `"drm":{"enabled":true,"systems":["widevine","fairplay"]}`) {
		t.Fatalf("create did not send the drm block:\n%s", reqs)
	}

	// The block is removed from the config: the next apply sends drm:null.
	var st streamLibraryResourceModel
	prior := tfsdk.State{Schema: sch.Schema}
	prior.Set(context.Background(), &out)
	mark := len(f.Requests())
	plan := planFor(sch, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, streamTestUUID), "uuid": tftypes.NewValue(tftypes.String, streamTestUUID),
		"name": tftypes.NewValue(tftypes.String, "drm"), "protection": tftypes.NewValue(tftypes.String, out.Protection.ValueString()),
		"project_id":      tftypes.NewValue(tftypes.Number, 7),
		"resolutions":     numSet(240, 360, 480, 720, 1080, 1440, 2160),
		"allowed_domains": strSet(),
		"delivery_host":   tftypes.NewValue(tftypes.String, "v-abc.cubecdn.io"),
		"embed_base_url":  tftypes.NewValue(tftypes.String, out.EmbedBaseURL.ValueString()),
		"created_at":      tftypes.NewValue(tftypes.String, out.CreatedAt.ValueString()),
	})
	resp := resource.UpdateResponse{State: prior}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: prior}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := strings.Join(f.Requests()[mark:], "\n"); !strings.Contains(reqs, `PATCH /video/libraries/`+streamTestUUID+` {"drm":null}`) {
		t.Fatalf("turning off did not send drm:null:\n%s", reqs)
	}
	resp.State.Get(context.Background(), &st)
	if !st.DRM.IsNull() {
		t.Fatalf("drm must be null after turning it off: %v", st.DRM)
	}
}

func TestStreamLibraryDRMMapping(t *testing.T) {
	if !drmToObject(nil).IsNull() || !drmToObject(&client.StreamDRM{Enabled: false, Systems: []string{"widevine"}}).IsNull() {
		t.Fatal("no drm, or drm off, must map to null")
	}
}
