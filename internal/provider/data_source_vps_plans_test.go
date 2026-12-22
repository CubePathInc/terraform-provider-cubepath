package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const plansJSON = `{"locations":[
 {"location_name":"Miami","description":"","clusters":[{"cluster_name":"c1","plans":[
   {"plan_name":"gp.small","ram":2048,"cpu":1,"storage":40,"bandwidth":1000,"price_per_hour":"0.01","spot":false},
   {"plan_name":"gp.small.spot","ram":2048,"cpu":1,"storage":40,"bandwidth":1000,"price_per_hour":"0.004","spot":true}]}]},
 {"location_name":"Houston","description":"","clusters":[{"cluster_name":"c2","plans":[
   {"plan_name":"gp.medium","ram":4096,"cpu":2,"storage":80,"bandwidth":1000,"price_per_hour":"0.02"}]}]}]}`

// The data source reads GET /vps/plans (the catalog that carries spot per plan, not /pricing).
func TestVPSPlansDataSourceSpot(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(plansJSON))
	}))
	t.Cleanup(srv.Close)
	c, err := client.NewClient("token", srv.URL, client.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := c.Pricing.Plans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if path != "/vps/plans" {
		t.Fatalf("read %s", path)
	}

	plans := vpsPlanModels(catalog.Locations, types.StringNull())
	if len(plans) != 3 {
		t.Fatalf("got %d plans", len(plans))
	}
	spot := map[string]bool{}
	for _, p := range plans {
		spot[p.PlanName.ValueString()] = p.Spot.ValueBool()
	}
	if spot["gp.small"] || !spot["gp.small.spot"] || spot["gp.medium"] {
		t.Fatalf("spot per plan: %v", spot)
	}

	miami := vpsPlanModels(catalog.Locations, types.StringValue("Miami"))
	if len(miami) != 2 {
		t.Fatalf("location filter: %d", len(miami))
	}
}

// A plan sold only by period comes with price_per_hour null: it stays null, never 0.
func TestVPSPlansPricePerHourNull(t *testing.T) {
	var catalog client.VPSPlansResponse
	body := `{"locations":[{"location_name":"Miami","description":"","clusters":[{"cluster_name":"c1","plans":[
 {"plan_name":"period.only","ram":2048,"cpu":1,"storage":40,"bandwidth":1000,"price_per_hour":null},
 {"plan_name":"gp.small","ram":2048,"cpu":1,"storage":40,"bandwidth":1000,"price_per_hour":"0.01"}]}]}]}`
	if err := json.Unmarshal([]byte(body), &catalog); err != nil {
		t.Fatal(err)
	}
	plans := vpsPlanModels(catalog.Locations, types.StringNull())
	if len(plans) != 2 {
		t.Fatalf("got %d plans", len(plans))
	}
	if !plans[0].PricePerHour.IsNull() {
		t.Errorf("period-only plan price_per_hour = %v, want null", plans[0].PricePerHour)
	}
	if plans[1].PricePerHour.IsNull() || plans[1].PricePerHour.ValueFloat64() != 0.01 {
		t.Errorf("hourly plan price_per_hour = %v, want 0.01", plans[1].PricePerHour)
	}
}
