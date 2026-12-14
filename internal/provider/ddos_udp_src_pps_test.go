package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// profileAPI answers GET with the stored profile body and records the body of every PUT to the
// profile itself.
func profileAPI(t *testing.T, stored string) (*client.Client, func() []map[string]interface{}) {
	t.Helper()
	var mu sync.Mutex
	var puts []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/profiles/203.0.113.10") {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]interface{}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			puts = append(puts, body)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(stored))
	}))
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []map[string]interface{} {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]interface{}(nil), puts...)
	}
}

func profileValues(srcPPS tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":                             tftypes.NewValue(tftypes.String, "203.0.113.10"),
		"ip_address":                     tftypes.NewValue(tftypes.String, "203.0.113.10"),
		"always_on_mitigation":           tftypes.NewValue(tftypes.Bool, true),
		"symmetric_routing":              tftypes.NewValue(tftypes.Bool, false),
		"udp_src_pps":                    srcPPS,
		"udp_validation_level_2_allowed": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
	}
	for _, f := range ddosProfileFields {
		values[f.name] = tftypes.NewValue(tftypes.Number, f.def)
	}
	return values
}

func createProfile(t *testing.T, stored string, plan, config tftypes.Value) (tfsdk.State, []map[string]interface{}) {
	t.Helper()
	ctx := context.Background()
	c, puts := profileAPI(t, stored)
	r := &ddosProfileResource{client: c}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(plan.Type(), nil)}}
	r.Create(ctx, resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: schemaResp.Schema, Raw: plan},
		Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: config},
	}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.State, puts()
}

func objectOf(t *testing.T, values map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	var schemaResp resource.SchemaResponse
	(&ddosProfileResource{}).Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	objType := schemaResp.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		if v, ok := values[name]; ok {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tftypes.NewValue(objType, vals)
}

// Not configured: udp_src_pps is not sent, and the state takes what the API reports.
func TestDDoSProfileCreateWithoutUDPSrcPPS(t *testing.T) {
	plan := objectOf(t, profileValues(tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)))
	config := objectOf(t, func() map[string]tftypes.Value {
		v := profileValues(tftypes.NewValue(tftypes.Number, nil))
		v["udp_validation_level_2_allowed"] = tftypes.NewValue(tftypes.Bool, nil)
		return v
	}())
	state, puts := createProfile(t, `{"udp_src_pps":0,"udp_validation_level_2_allowed":true}`, plan, config)
	if len(puts) != 1 {
		t.Fatalf("puts %v", puts)
	}
	if _, ok := puts[0]["udp_src_pps"]; ok {
		t.Fatalf("udp_src_pps must not be sent when it is not configured: %v", puts[0])
	}
	if _, ok := puts[0]["udp_validation_level_2_allowed"]; ok {
		t.Fatalf("the read only flag must not be sent: %v", puts[0])
	}
	var got types.Int64
	var allowed types.Bool
	state.GetAttribute(context.Background(), path.Root("udp_src_pps"), &got)
	state.GetAttribute(context.Background(), path.Root("udp_validation_level_2_allowed"), &allowed)
	if got.IsUnknown() || got.ValueInt64() != 0 || !allowed.ValueBool() {
		t.Fatalf("udp_src_pps %v allowed %v", got, allowed)
	}
}

// Configured: it is sent, and an explicit 0 is sent too (back to the default).
func TestDDoSProfileCreateWithUDPSrcPPS(t *testing.T) {
	for _, want := range []int64{500, 0} {
		v := tftypes.NewValue(tftypes.Number, want)
		plan := objectOf(t, profileValues(v))
		config := objectOf(t, func() map[string]tftypes.Value {
			vals := profileValues(v)
			vals["udp_validation_level_2_allowed"] = tftypes.NewValue(tftypes.Bool, nil)
			return vals
		}())
		state, puts := createProfile(t, `{"udp_src_pps":0,"udp_validation_level_2_allowed":false}`, plan, config)
		if got, ok := puts[0]["udp_src_pps"]; !ok || got != float64(want) {
			t.Fatalf("want %d, body %v", want, puts[0])
		}
		var got types.Int64
		state.GetAttribute(context.Background(), path.Root("udp_src_pps"), &got)
		if got.ValueInt64() != want {
			t.Fatalf("state %v, want %d", got, want)
		}
	}
}

// The value of a profile that is not configured stays in the plan, so the default or a value set
// elsewhere is not a change.
func TestUDPSrcPPSKeepsStateWhenUnset(t *testing.T) {
	ctx := context.Background()
	m := keepStateInt64WhenUnset{}
	run := func(state, config types.Int64, hasState bool) types.Int64 {
		req := modifierReq(state, config, hasState)
		resp := planResp(config)
		m.PlanModifyInt64(ctx, req, &resp)
		return resp.PlanValue
	}
	if got := run(types.Int64Value(0), types.Int64Null(), true); got.IsUnknown() || got.ValueInt64() != 0 {
		t.Fatalf("got %v", got)
	}
	if got := run(types.Int64Value(500), types.Int64Null(), true); got.ValueInt64() != 500 {
		t.Fatalf("got %v", got)
	}
	if got := run(types.Int64Value(500), types.Int64Value(700), true); got.ValueInt64() != 700 {
		t.Fatalf("got %v", got)
	}
}

func TestUDPSrcPPSValidator(t *testing.T) {
	v := int64OrZeroOrBetween{min: 100, max: 65534}
	for n, ok := range map[int64]bool{0: true, 1: false, 99: false, 100: true, 65534: true, 65535: false} {
		resp := validatorResp()
		v.ValidateInt64(context.Background(), validatorReq(n), &resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("%d: valid=%v diags=%v", n, ok, resp.Diagnostics)
		}
	}
}

func modifierReq(state, config types.Int64, hasState bool) planmodifier.Int64Request {
	raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
	if !hasState {
		raw = tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, nil)
	}
	return planmodifier.Int64Request{State: tfsdk.State{Raw: raw}, StateValue: state, ConfigValue: config}
}

func planResp(config types.Int64) planmodifier.Int64Response {
	return planmodifier.Int64Response{PlanValue: config}
}

func validatorReq(n int64) validator.Int64Request {
	return validator.Int64Request{ConfigValue: types.Int64Value(n)}
}

func validatorResp() validator.Int64Response { return validator.Int64Response{} }
