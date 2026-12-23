package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// limitedServer answers the project list with no projects (so every VPS is a 404) and adds the
// limited header when limited is set.
func limitedServer(t *testing.T, limited bool) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited {
			w.Header().Set(LimitedHeader, "projects")
		}
		if r.URL.Path == "/projects/" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient("token", srv.URL, WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLimitedIsMarkedByTheHeaderOnAnyStatus(t *testing.T) {
	for _, status := range []int{200, 404, 403, 429, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(LimitedHeader, "projects")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{}`))
		}))
		c, err := NewClient("token", srv.URL, WithMaxRetries(0))
		if err != nil {
			t.Fatal(err)
		}
		if c.Limited() {
			t.Fatal("limited before any answer")
		}
		_ = c.Get(context.Background(), "/x", nil)
		if !c.Limited() {
			t.Errorf("status %d: the header did not mark the client", status)
		}
		srv.Close()
	}
}

func TestLimitedIsSafeForConcurrentRequests(t *testing.T) {
	c := limitedServer(t, true)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Get(context.Background(), "/x", nil)
			_ = c.Limited()
		}()
	}
	wg.Wait()
	if !c.Limited() {
		t.Fatal("not marked")
	}
}

func TestIsGoneAndNotGone(t *testing.T) {
	notFound := &APIError{StatusCode: 404, Message: "Not Found"}
	wrapped := errors.Join(errors.New("context"), notFound)
	unlimited := limitedServer(t, false)
	limited := limitedServer(t, true)
	_ = limited.Get(context.Background(), "/x", nil)

	if !unlimited.IsGone(notFound) || !unlimited.IsGone(wrapped) {
		t.Error("an unlimited client must read a 404, wrapped or not, as gone")
	}
	if limited.IsGone(notFound) || limited.IsGone(wrapped) {
		t.Error("a limited client must never read a 404 as gone")
	}
	if unlimited.IsGone(&APIError{StatusCode: 403}) || unlimited.IsGone(nil) {
		t.Error("only a 404 is gone")
	}
	if err := limited.NotGone(wrapped); err == nil || !strings.Contains(err.Error(), "terraform state rm") || !errors.Is(err, wrapped) {
		t.Errorf("a limited 404 must explain terraform state rm and keep the cause: %v", err)
	}
	if err := unlimited.NotGone(notFound); err != notFound {
		t.Errorf("an unlimited client leaves the error as it is: %v", err)
	}
	if limited.NotGone(nil) != nil {
		t.Error("nil stays nil")
	}
	forbidden := &APIError{StatusCode: 403}
	if limited.NotGone(forbidden) != forbidden || !forbidden.IsForbidden() {
		t.Error("a 403 is left as it is and IsForbidden sees it")
	}
}

// A VPS that is no longer in the list is a 404 for an unlimited token (deleted) and an error
// for a limited one (it may have moved to a project the token does not see).
func TestWaitForVPSDestroyAndStatusOnALimitedToken(t *testing.T) {
	ctx := context.Background()

	c := limitedServer(t, false)
	if err := c.VPS.WaitForVPSDestroy(ctx, 42, 30*time.Second); err != nil {
		t.Fatalf("unlimited: a VPS that is not found is destroyed: %v", err)
	}

	c = limitedServer(t, true)
	err := c.VPS.WaitForVPSDestroy(ctx, 42, 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "terraform state rm") {
		t.Fatalf("limited: a 404 while waiting for the destroy must be an error: %v", err)
	}
	if _, err := c.VPS.WaitForVPSStatus(ctx, 42, []string{"running"}, 30*time.Second); err == nil || !strings.Contains(err.Error(), "terraform state rm") {
		t.Fatalf("limited: a 404 while waiting for a status must be an error: %v", err)
	}
}
