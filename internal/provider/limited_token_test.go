package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// notFoundAPI is an API that does not know any resource: the project list is empty and every
// other route answers 404. With limited it adds X-CubePath-Limited: projects to every answer,
// as the API does for a token limited to projects.
func notFoundAPI(t *testing.T, limited bool) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited {
			w.Header().Set(client.LimitedHeader, "projects")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/projects/" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// configured returns a new resource wired to c.
func configured(t *testing.T, newResource func() resource.Resource, c *client.Client) resource.Resource {
	t.Helper()
	r := newResource()
	cr, ok := r.(resource.ResourceWithConfigure)
	if !ok {
		t.Fatalf("%T has no Configure", r)
	}
	var resp resource.ConfigureResponse
	cr.Configure(context.Background(), resource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return r
}

// filledState is a state in which every string is "1", every number 1 and every bool false, so
// that a Read or Delete reaches the API; nested attributes stay null.
func filledState(t *testing.T, r resource.Resource) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	objType := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		switch {
		case typ.Is(tftypes.String):
			vals[name] = tftypes.NewValue(typ, "1")
		case typ.Is(tftypes.Number):
			vals[name] = tftypes.NewValue(typ, 1)
		case typ.Is(tftypes.Bool):
			vals[name] = tftypes.NewValue(typ, false)
		default:
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objType, vals)}
}

func typeNameOf(r resource.Resource) string {
	var resp resource.MetadataResponse
	r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "cubepath"}, &resp)
	return resp.TypeName
}

func allResources(t *testing.T) map[string]func() resource.Resource {
	t.Helper()
	out := map[string]func() resource.Resource{}
	for _, f := range New("test")().Resources(context.Background()) {
		out[typeNameOf(f())] = f
	}
	if len(out) < 40 {
		t.Fatalf("only %d resources found", len(out))
	}
	return out
}

// readState runs the Read of r on state and returns its answer.
func readState(t *testing.T, r resource.Resource, state tfsdk.State) *resource.ReadResponse {
	t.Helper()
	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	return resp
}

// Every resource, one by one, so that a resource added later is covered without touching this
// test: with a token limited to projects a 404 in Read keeps the resource in the state (and says
// why); a resource dropped from the state would be created, and billed, again by the next apply.
func TestLimitedTokenNeverDropsAResourceOnANotFoundRead(t *testing.T) {
	for name, newResource := range allResources(t) {
		t.Run(name, func(t *testing.T) {
			c := notFoundAPI(t, true)
			r := configured(t, newResource, c)
			resp := readState(t, r, filledState(t, r))
			if resp.State.Raw.IsNull() {
				t.Fatalf("%s Read dropped the resource from the state with a limited token", name)
			}
		})
	}
}

// With a token that is not limited the reads still drop what the API does not find: the
// behaviour is the one of the versions before 0.26.0.
func TestUnlimitedTokenKeepsDroppingAResourceOnANotFoundRead(t *testing.T) {
	dropped := 0
	for name, newResource := range allResources(t) {
		c := notFoundAPI(t, false)
		r := configured(t, newResource, c)
		if resp := readState(t, r, filledState(t, r)); resp.State.Raw.IsNull() && !resp.Diagnostics.HasError() {
			dropped++
		} else {
			t.Logf("%s: kept in the state (error or not read from the API)", name)
		}
	}
	if dropped < 20 {
		t.Fatalf("only %d resources are dropped on a 404 without a limited token: the helpers lost the old behaviour", dropped)
	}
}

// A delete that finds nothing is "already gone" for an unlimited token and an error for a limited
// one: the resource may be outside the projects of the token. Every resource whose delete treats a
// 404 as done without a limited token must, with one, fail and say how to leave.
func TestLimitedTokenNeverTreatsANotFoundDeleteAsDone(t *testing.T) {
	forgiving := 0
	for name, newResource := range allResources(t) {
		if name == "cubepath_baremetal" {
			continue // it never calls the API: a destroy only removes it from the state
		}
		t.Run(name, func(t *testing.T) {
			deleteWith := func(limited bool) *resource.DeleteResponse {
				r := configured(t, newResource, notFoundAPI(t, limited))
				state := filledState(t, r)
				resp := &resource.DeleteResponse{State: state}
				r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
				return resp
			}
			unlimited := deleteWith(false)
			limited := deleteWith(true)
			if !limited.Diagnostics.HasError() {
				t.Fatalf("%s Delete finished without error on a 404 with a limited token", name)
			}
			if !unlimited.Diagnostics.HasError() {
				forgiving++
				var text strings.Builder
				for _, d := range limited.Diagnostics.Errors() {
					text.WriteString(d.Summary() + " " + d.Detail())
				}
				if !strings.Contains(text.String(), "terraform state rm") {
					t.Fatalf("the error does not say how to leave: %q", text.String())
				}
			}
		})
	}
	if forgiving < 15 {
		t.Fatalf("only %d resources treat a 404 in Delete as done without a limited token: the helpers lost the old behaviour", forgiving)
	}
}

func TestLimitedTokenReadErrorSaysHowToLeave(t *testing.T) {
	cases := map[string]string{
		"cubepath_vps": "", "cubepath_network": "", "cubepath_ssh_key": "", "cubepath_firewall_group": "",
		"cubepath_loadbalancer": "", "cubepath_object_storage_bucket": "", "cubepath_dns_zone": "", "cubepath_dns_record": "",
	}
	all := allResources(t)
	for name := range cases {
		t.Run(name, func(t *testing.T) {
			newResource, ok := all[name]
			if !ok {
				t.Fatalf("no resource %s", name)
			}
			c := notFoundAPI(t, true)
			r := configured(t, newResource, c)
			resp := readState(t, r, filledState(t, r))
			if resp.State.Raw.IsNull() {
				t.Fatal("dropped from the state")
			}
			var text strings.Builder
			for _, d := range resp.Diagnostics.Errors() {
				text.WriteString(d.Summary() + " " + d.Detail())
			}
			if !strings.Contains(text.String(), "terraform state rm") {
				t.Fatalf("the error does not say how to leave: %q", text.String())
			}
		})
	}
}

// The header may arrive on any answer, a 404 or a GraphQL one included, and the mark stays.
func TestClientLimitedIsSetByTheHeaderOnAnyAnswerAndStays(t *testing.T) {
	var limited atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.Header().Set(client.LimitedHeader, "projects")
		}
		if r.URL.Path == "/graphql" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
	}))
	defer srv.Close()
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = c.Get(ctx, "/anything", nil)
	if c.Limited() {
		t.Fatal("limited without the header")
	}
	limited.Store(true)
	var out map[string]any
	if err := c.GraphQL(ctx, "{ x }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if !c.Limited() {
		t.Fatal("the header on a GraphQL answer must mark the client")
	}
	limited.Store(false)
	_ = c.Get(ctx, "/anything", nil)
	if !c.Limited() {
		t.Fatal("the mark must stay for the life of the client")
	}
}

// No resource may use RemoveResource or read a 404 by itself: it goes through readGone,
// readMissing, deleteGone or goneAfterDelete (internal/provider/helpers.go), which know about limited
// tokens. This catches the next resource that forgets.
func TestResourcesOnlyDecideANotFoundThroughTheHelpers(t *testing.T) {
	files, err := filepath.Glob("resource_*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no resource files", err)
	}
	forbidden := regexp.MustCompile(`\.RemoveResource\(|\bisNotFound\(|\.IsNotFound\(\)|\.\(\*client\.APIError\)`)
	// resource_baremetal.go answers a 404 with an error whatever the token (the next plan would
	// buy another server), so it needs no helper.
	allowed := map[string]bool{"resource_baremetal.go": true}
	var bad []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if forbidden.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				bad = append(bad, f+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("use readGone, readMissing, deleteGone or goneAfterDelete instead:\n%s", strings.Join(bad, "\n"))
	}
}

// The same with the fake API of the baremetal tests, which keeps its project list: a VPS, a network, an SSH key, a
// firewall group, a load balancer, a bucket and a DNS zone that the API does not know are a 404 (made up from the
// project list or returned by the API). Without the header the resource leaves the state; with it, it stays and the
// error says how to leave.
func TestFakeAPINotFoundWithAndWithoutTheLimitedHeader(t *testing.T) {
	all := allResources(t)
	for _, name := range []string{
		"cubepath_vps", "cubepath_network", "cubepath_ssh_key", "cubepath_firewall_group",
		"cubepath_loadbalancer", "cubepath_object_storage_bucket", "cubepath_dns_zone", "cubepath_dns_record",
	} {
		for _, limited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/limited=%v", name, limited), func(t *testing.T) {
				f, srv := newFakeCubepathAPI(t)
				f.limited = limited
				c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
				if err != nil {
					t.Fatal(err)
				}
				r := configured(t, all[name], c)
				state := filledState(t, r)
				resp := readState(t, r, state)
				if limited {
					if resp.State.Raw.IsNull() || !resp.Diagnostics.HasError() {
						t.Fatal("a limited token must keep the resource and fail the read")
					}
				} else if !resp.State.Raw.IsNull() && !resp.Diagnostics.HasError() {
					t.Fatal("an unlimited token must drop the resource or fail the read")
				}
				del := &resource.DeleteResponse{State: state}
				r.Delete(context.Background(), resource.DeleteRequest{State: state}, del)
				if limited && !del.Diagnostics.HasError() {
					t.Fatal("a limited token must not take a 404 on delete as done")
				}
			})
		}
	}
}

// deleteThenGoneAPI accepts every DELETE (and the POST that destroys a VPS) with deleteStatus and answers 404 to everything else,
// like an API that has just removed the resource the delete named. With limited it adds
// X-CubePath-Limited: projects to every answer.
func deleteThenGoneAPI(t *testing.T, limited bool, deleteStatus int) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited {
			w.Header().Set(client.LimitedHeader, "projects")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodDelete || (r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/vps/destroy/")):
			w.WriteHeader(deleteStatus)
			_, _ = w.Write([]byte(`{"detail":"Conflict"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The resources that wait for the delete to finish, with their name.
var waitingDeletes = []string{
	"cubepath_vps", "cubepath_kubernetes_cluster", "cubepath_managed_database",
	"cubepath_object_storage_bucket", "cubepath_object_storage_access_key",
	"cubepath_object_storage_replication", "cubepath_object_storage_event_rule",
	"cubepath_managed_database_topic", "cubepath_managed_database_acl",
	"cubepath_managed_database_database", "cubepath_managed_database_user",
}

func deleteResponse(t *testing.T, newResource func() resource.Resource, c *client.Client) *resource.DeleteResponse {
	t.Helper()
	r := configured(t, newResource, c)
	state := filledState(t, r)
	resp := &resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
	return resp
}

// D-b: when the API accepted OUR delete (2xx), a 404 in the wait that follows is the expected
// outcome (we deleted it), with a limited token as well; the destroy finishes without error.
func TestLimitedTokenDeleteAcceptedThenNotFoundInTheWaitIsDeleted(t *testing.T) {
	all := allResources(t)
	for _, name := range waitingDeletes {
		t.Run(name, func(t *testing.T) {
			newResource, ok := all[name]
			if !ok {
				t.Fatalf("no resource %s", name)
			}
			for _, limited := range []bool{false, true} {
				resp := deleteResponse(t, newResource, deleteThenGoneAPI(t, limited, http.StatusOK))
				if resp.Diagnostics.HasError() {
					t.Fatalf("limited=%v: an accepted delete followed by a 404 must finish: %v", limited, resp.Diagnostics)
				}
			}
		})
	}
}

// After a 409 the delete was not ours (somebody else's is running): with a limited token the
// 404 of the wait stays an error, because the resource may have left the projects of the token.
// Without a limited token it is still "deleted".
func TestLimitedTokenConflictThenNotFoundInTheWaitIsStillAnError(t *testing.T) {
	all := allResources(t)
	checked := 0
	// the others retry a 409 for minutes before they wait
	for _, name := range []string{
		"cubepath_object_storage_access_key", "cubepath_object_storage_replication",
		"cubepath_managed_database_topic", "cubepath_managed_database_acl",
		"cubepath_managed_database_database", "cubepath_managed_database_user",
	} {
		t.Run(name, func(t *testing.T) {
			newResource := all[name]
			if newResource == nil {
				t.Fatalf("no resource %s", name)
			}
			unlimited := deleteResponse(t, newResource, deleteThenGoneAPI(t, false, http.StatusConflict))
			limited := deleteResponse(t, newResource, deleteThenGoneAPI(t, true, http.StatusConflict))
			if unlimited.Diagnostics.HasError() {
				// this resource retries or fails on a 409 before waiting: nothing to compare
				return
			}
			checked++
			if !limited.Diagnostics.HasError() {
				t.Fatal("limited: a 404 in the wait after a 409 must be an error")
			}
		})
	}
	if checked < 3 {
		t.Fatalf("only %d resources wait after a 409: the test lost its meaning", checked)
	}
}
