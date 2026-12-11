package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
)

const usageFixtureDir = "../testdata/restshape/object-storage-usage/"

// The data source keeps the schema it had with REST: same attributes, same bucket fields.
func TestObjectStorageUsageSchemaIsUnchanged(t *testing.T) {
	var resp datasource.SchemaResponse
	(&objectStorageUsageDataSource{}).Schema(context.Background(), datasource.SchemaRequest{}, &resp)
	var top []string
	for name := range resp.Schema.Attributes {
		top = append(top, name)
	}
	sort.Strings(top)
	want := []string{"buckets", "id", "metrics_available", "period", "project_id", "projected_cost", "total_cost"}
	if len(top) != len(want) {
		t.Fatalf("attributes %v, want %v", top, want)
	}
	for i := range want {
		if top[i] != want[i] {
			t.Fatalf("attributes %v, want %v", top, want)
		}
	}
}

// Reading the data source against a server that answers the GraphQL fixture gives the values of the REST fixture.
func TestObjectStorageUsageReadsThroughGraphQL(t *testing.T) {
	gql, err := os.ReadFile(usageFixtureDir + "graphql.response.json")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		_, _ = w.Write(gql)
	}))
	defer srv.Close()
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	d := &objectStorageUsageDataSource{client: c}
	var sresp datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &sresp)
	objType := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(typ, nil)
	}
	vals["period"] = tftypes.NewValue(tftypes.String, "2026-11")
	cfg := tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(objType, vals)}
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(objType, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: cfg}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	var got objectStorageUsageDataSourceModel
	if diags := resp.State.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	if len(paths) != 1 || paths[0] != "POST /graphql" {
		t.Fatalf("requests %v", paths)
	}
	if got.ID.ValueString() != "object_storage_usage_2026-11" || got.Period.ValueString() != "2026-11" ||
		!got.MetricsAvailable.ValueBool() || got.TotalCost.ValueFloat64() != 0.0643 || got.ProjectedCost.ValueFloat64() != 0.0643 {
		t.Fatalf("got %+v", got)
	}
	if len(got.Buckets) != 2 {
		t.Fatalf("buckets %+v", got.Buckets)
	}
	b := got.Buckets[0]
	if b.UUID.ValueString() != "a1b2c3d4-0000-4000-8000-00000000b001" || b.Name.ValueString() != "assets-prod" ||
		b.StorageGiBMonth.ValueFloat64() != 2 || b.EgressBytes.ValueInt64() != 52428800 ||
		b.ClassARequests.ValueInt64() != 1200 || b.ClassBRequests.ValueInt64() != 45000 || b.Cost.ValueFloat64() != 0.0432 {
		t.Fatalf("bucket %+v", b)
	}
}
