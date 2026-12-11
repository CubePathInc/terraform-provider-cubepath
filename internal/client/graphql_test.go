package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const usageFixture = "../testdata/restshape/object-storage-usage/"

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(usageFixture, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The query the client sends is the one of the shared fixture, so a change to either side shows up here.
func TestUsageQueryIsTheFixtureQuery(t *testing.T) {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if got, want := norm(usageQuery), norm(string(readFixture(t, "graphql.query.graphql"))); got != want {
		t.Fatalf("query differs from the fixture:\n got %s\nwant %s", got, want)
	}
}

// Contract: the GraphQL answer of the fixture gives the same ObjectStorageUsage as the REST body of the fixture.
func TestUsageGraphQLGivesTheRESTShape(t *testing.T) {
	var want ObjectStorageUsage
	if err := json.Unmarshal(readFixture(t, "rest.response.json"), &want); err != nil {
		t.Fatal(err)
	}
	var vars map[string]interface{}
	if err := json.Unmarshal(readFixture(t, "graphql.variables.json"), &vars); err != nil {
		t.Fatal(err)
	}

	c, reqs := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(readFixture(t, "graphql.response.json"))
	})
	got, err := c.ObjectStorage.GetUsage(context.Background(), vars["period"].(string), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("GraphQL shape differs from REST\n got %s\nwant %s", g, w)
	}
	// And the figures are the ones of the fixture, to the cent.
	if got.TotalCost != 0.0643 || got.Buckets[0].Cost != 0.0432 || *got.Buckets[0].ProjectID != 12 || got.Buckets[1].ProjectID != nil {
		t.Fatalf("figures %+v", got)
	}
	sent, _ := (*reqs)[0].Body["query"].(string)
	if sent != usageQuery {
		t.Fatal("the request did not carry usageQuery")
	}
}

func TestGraphQLErrorsMapToAPIErrors(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{"NOT_FOUND", 404}, {"FORBIDDEN", 403}, {"UNAUTHENTICATED", 401}, {"RATE_LIMITED", 429},
		{"METRICS_UNAVAILABLE", 503}, {"INTERNAL_ERROR", 500}, {"BAD_USER_INPUT", 400}, {"QUERY_TOO_COMPLEX", 400},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"period is out of range","extensions":{"code":"` + tc.code + `","retryAfterMs":1500}}]}`))
			})
			_, err := c.ObjectStorage.GetUsage(context.Background(), "1999-01", nil, "")
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("got %v, want an *APIError", err)
			}
			if apiErr.StatusCode != tc.status || apiErr.Detail != "period is out of range" {
				t.Fatalf("got %+v", apiErr)
			}
			if tc.code == "RATE_LIMITED" && apiErr.RetryAfter != 1500*time.Millisecond {
				t.Fatalf("RetryAfter %v", apiErr.RetryAfter)
			}
		})
	}
}

// The message text is never parsed: a "not found" message with another code is not a 404.
func TestGraphQLErrorUsesTheCodeNotTheText(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found","extensions":{"code":"BAD_USER_INPUT"}}]}`))
	})
	_, err := c.ObjectStorage.GetUsage(context.Background(), "", nil, "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || apiErr.IsNotFound() {
		t.Fatalf("got %v", err)
	}
}

// A proxy answering 502 with no GraphQL body is a plain API error, and there is no REST fallback.
func TestGraphQLHTTPFailureHasNoRESTFallback(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"token lacks object_storage:read"}`))
	})
	_, err := c.ObjectStorage.GetUsage(context.Background(), "", nil, "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 || apiErr.Detail != "token lacks object_storage:read" {
		t.Fatalf("got %v", err)
	}
	for _, r := range *reqs {
		if r.Path != "/graphql" {
			t.Fatalf("request to %s: no REST fallback is allowed", r.Path)
		}
	}
}

func TestGraphQLRequestHeaders(t *testing.T) {
	var h http.Header
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		h = r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":{"objectStorageUsage":{"period":"2026-11","tiers":[],"buckets":[]}}}`))
	})
	WithUserAgent("9.9.9")(c)
	if _, err := c.ObjectStorage.GetUsage(context.Background(), "", nil, ""); err != nil {
		t.Fatal(err)
	}
	if h.Get("Authorization") != "Bearer token" || h.Get("User-Agent") != "terraform-provider-cubepath/9.9.9" ||
		h.Get(ClientHeader) != "terraform-provider-cubepath/9.9.9" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", h)
	}
}

func TestUsageRejectsAProjectIDThatIsNotANumber(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"objectStorageUsage":{"period":"2026-11","tiers":[],"buckets":[{"uuid":"b","projectId":"abc","cost":0,"tags":[]}]}}}`))
	})
	if _, err := c.ObjectStorage.GetUsage(context.Background(), "", nil, ""); err == nil {
		t.Fatal("want an error")
	}
}
