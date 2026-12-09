package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func rateLimitedClient(t *testing.T, retryAfter string, okAfterFirst bool, calls *int32) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if atomic.AddInt32(calls, 1) > 1 && okAfterFirst {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"You can release at most 3 floating IPs per day"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient("token", srv.URL, WithMaxRetries(2), WithRetryWaitMin(time.Millisecond), WithRetryWaitMax(5*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRateLimitLongRetryAfterIsNotRetried(t *testing.T) {
	var calls int32
	c := rateLimitedClient(t, "86400", false, &calls)
	_, err := c.doRequest(context.Background(), http.MethodDelete, "/floating_ips/x", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 429 || ae.RetryAfter != 86400*time.Second {
		t.Errorf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "You can release at most 3 floating IPs per day") || strings.Contains(err.Error(), "max retries") {
		t.Errorf("message lost: %v", err)
	}
}

func TestRateLimitShortRetryAfterIsHonoured(t *testing.T) {
	var calls int32
	c := rateLimitedClient(t, "1", true, &calls)
	start := time.Now()
	resp, err := c.doRequest(context.Background(), http.MethodGet, "/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 2 || time.Since(start) < time.Second {
		t.Errorf("calls = %d, elapsed = %v", calls, time.Since(start))
	}
}

func TestRateLimitExhaustedKeepsDetail(t *testing.T) {
	var calls int32
	c := rateLimitedClient(t, "", false, &calls)
	_, err := c.doRequest(context.Background(), http.MethodGet, "/x", nil)
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "per day") {
		t.Errorf("unexpected error: %v", err)
	}
}
