package client

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestVPSSpotBlockDecodes(t *testing.T) {
	var spot VPS
	raw := `{"id":7,"plan":{"plan_name":"gp.small.spot","spot":true},"spot":{"interruption":{"id":"i1","action":"delete","notice_at":"2026-12-10T10:00:00Z","action_at":"2026-12-10T10:02:00Z","hard_stop_at":"2026-12-10T10:02:30Z"},"interruption_risk":"elevated"}}`
	if err := json.Unmarshal([]byte(raw), &spot); err != nil {
		t.Fatal(err)
	}
	if !spot.Plan.Spot || spot.Spot == nil || spot.Spot.InterruptionRisk != "elevated" ||
		spot.Spot.Interruption == nil || spot.Spot.Interruption.ActionAt != "2026-12-10T10:02:00Z" {
		t.Fatalf("got %+v", spot)
	}

	var plain VPS
	if err := json.Unmarshal([]byte(`{"id":8,"plan":{"plan_name":"gp.small"},"spot":null}`), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.Plan.Spot || plain.Spot != nil {
		t.Fatalf("a VPS that is not spot has no spot block: %+v", plain)
	}

	var calm VPS
	if err := json.Unmarshal([]byte(`{"id":9,"spot":{"interruption":null,"interruption_risk":"normal"}}`), &calm); err != nil {
		t.Fatal(err)
	}
	if calm.Spot == nil || calm.Spot.Interruption != nil {
		t.Fatalf("got %+v", calm.Spot)
	}
}

func TestSpotEventRuleRoutes(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"uuid":"r1","name":"failover","destination_uuid":"d1","events":["vps.spot.interrupted"],"project_id":null,"enabled":true}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[{"uuid":"r1","name":"failover","destination_uuid":"d1","events":["vps.spot.interrupted"],"project_id":7,"enabled":false}]`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"uuid":"r1","name":"x","destination_uuid":"d1","events":[],"enabled":false}`))
		default:
			_, _ = w.Write([]byte(`{"detail":"ok"}`))
		}
	})
	ctx := context.Background()

	created, err := c.Spot.CreateEventRule(ctx, &CreateSpotEventRuleRequest{
		Name: "failover", DestinationUUID: "d1", Events: []string{SpotEventInterrupted}, Enabled: true,
	})
	if err != nil || created.UUID != "r1" || created.ProjectID != nil {
		t.Fatalf("got %+v, %v", created, err)
	}
	if b := (*reqs)[0].Body; (*reqs)[0].Path != "/spot/event-rules" || b["project_id"] != nil || b["enabled"] != true || b["destination_uuid"] != "d1" {
		t.Fatalf("body %v", b)
	}

	rule, err := c.Spot.GetEventRule(ctx, "r1")
	if err != nil || rule == nil || rule.ProjectID == nil || *rule.ProjectID != 7 || rule.Enabled {
		t.Fatalf("got %+v, %v", rule, err)
	}
	if missing, err := c.Spot.GetEventRule(ctx, "r9"); err != nil || missing != nil {
		t.Fatalf("absent rule must be nil: %+v, %v", missing, err)
	}

	off := false
	if _, err := c.Spot.UpdateEventRule(ctx, "r1", &UpdateSpotEventRuleRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	put := (*reqs)[3]
	if put.Method != http.MethodPut || put.Path != "/spot/event-rules/r1" || len(put.Body) != 1 || put.Body["enabled"] != false {
		t.Fatalf("put must send only enabled: %+v", put)
	}

	if err := c.Spot.DeleteEventRule(ctx, "a/b"); err != nil {
		t.Fatal(err)
	}
	if del := (*reqs)[4]; del.Method != http.MethodDelete || del.Path != "/spot/event-rules/a/b" {
		t.Fatalf("got %+v", del)
	}
}
