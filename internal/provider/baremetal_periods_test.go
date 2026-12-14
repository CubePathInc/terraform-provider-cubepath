package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func billingPlanModel(period types.String) baremetalResourceModel {
	attrTypes := map[string]attr.Type{
		"create": types.StringType, "delete": types.StringType,
	}
	return baremetalResourceModel{
		BillingPeriod: period,
		SSHKeyIDs:     types.ListNull(types.Int64Type),
		Timeouts:      timeouts.Value{Object: types.ObjectNull(attrTypes)},
	}
}

func runModifyPlan(t *testing.T, state, plan types.String) resource.ModifyPlanResponse {
	t.Helper()
	r := &baremetalResource{}
	var sch resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sch)
	st := tfsdk.State{Schema: sch.Schema}
	pl := tfsdk.Plan{Schema: sch.Schema}
	if diags := st.Set(context.Background(), billingPlanModel(state)); diags.HasError() {
		t.Fatal(diags)
	}
	if diags := pl.Set(context.Background(), billingPlanModel(plan)); diags.HasError() {
		t.Fatal(diags)
	}
	resp := resource.ModifyPlanResponse{Plan: pl}
	r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{State: st, Plan: pl}, &resp)
	return resp
}

func TestBaremetalBillingPeriodChangeIsRefused(t *testing.T) {
	resp := runModifyPlan(t, types.StringValue("monthly"), types.StringValue("yearly"))
	if !resp.Diagnostics.HasError() {
		t.Fatal("changing billing_period on an existing server must fail the plan")
	}
	if got := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(got, "cannot be changed from Terraform") {
		t.Fatalf("unclear error: %s", got)
	}
}

func TestBaremetalBillingPeriodUnchangedOrUnknownIsAccepted(t *testing.T) {
	for name, plan := range map[string]types.String{"same": types.StringValue("quarterly"), "unknown": types.StringUnknown()} {
		if resp := runModifyPlan(t, types.StringValue("quarterly"), plan); resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", name, resp.Diagnostics)
		}
	}
	if resp := runModifyPlan(t, types.StringNull(), types.StringValue("monthly")); resp.Diagnostics.HasError() {
		t.Fatalf("a state without the value (older provider) must not fail: %v", resp.Diagnostics)
	}
}

func TestBaremetalBillingPeriodReadBack(t *testing.T) {
	r := &baremetalResource{}
	var diags = resource.CreateResponse{}
	cases := []struct {
		name    string
		pricing *client.BaremetalPricing
		before  types.String
		want    string
	}{
		{"from the API", &client.BaremetalPricing{BillingPeriod: "semiannually"}, types.StringValue("monthly"), "semiannually"},
		{"import", &client.BaremetalPricing{BillingPeriod: "yearly"}, types.StringNull(), "yearly"},
		{"no pricing keeps the planned value", nil, types.StringValue("quarterly"), "quarterly"},
		{"no pricing, nothing known", nil, types.StringUnknown(), "monthly"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := baremetalResourceModel{BillingPeriod: tc.before, NetworkID: types.Int64Null()}
			r.updateStateFromBaremetal(context.Background(), &state, &client.Baremetal{ID: "u", Pricing: tc.pricing}, &diags.Diagnostics)
			if state.BillingPeriod.ValueString() != tc.want {
				t.Fatalf("got %q, want %q", state.BillingPeriod.ValueString(), tc.want)
			}
		})
	}
}

func TestBaremetalModelsDataSourceExposesPrices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"locations":[{"location_name":"us-mia-1","description":"Miami","models":[{
			"model_name":"c1.metal.plus","price":100,"setup":20,"discount_value":0,"discount_type":"fixed","stock_available":2,
			"prices":[{"period":"monthly","months":1,"price":100,"setup_fee":20,"monthly_equivalent":100,"discount_percent":0},
			{"period":"quarterly","months":3,"price":285,"setup_fee":20,"monthly_equivalent":95,"discount_percent":5}]}]}]}`))
	}))
	defer srv.Close()
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	d := &baremetalModelsDataSource{client: c}
	var sch datasource.SchemaResponse
	d.Schema(context.Background(), datasource.SchemaRequest{}, &sch)
	objType := sch.Schema.Type().TerraformType(context.Background())
	cfg := tfsdk.Config{Schema: sch.Schema, Raw: tftypes.NewValue(objType, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, nil), "location_name": tftypes.NewValue(tftypes.String, nil),
		"models": tftypes.NewValue(objType.(tftypes.Object).AttributeTypes["models"], nil),
	})}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(objType, nil)}}
	d.Read(context.Background(), datasource.ReadRequest{Config: cfg}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var out baremetalModelsModel
	if diags := resp.State.Get(context.Background(), &out); diags.HasError() {
		t.Fatal(diags)
	}
	if len(out.Models) != 1 || len(out.Models[0].Prices) != 2 {
		t.Fatalf("%+v", out)
	}
	q := out.Models[0].Prices[1]
	if q.Period.ValueString() != "quarterly" || q.Months.ValueInt64() != 3 || q.Price.ValueFloat64() != 285 ||
		q.MonthlyEquivalent.ValueFloat64() != 95 || q.DiscountPercent.ValueFloat64() != 5 || q.SetupFee.ValueFloat64() != 20 {
		t.Fatalf("quarterly row %+v", q)
	}
}
