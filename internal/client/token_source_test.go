package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type countingTokens struct{ n int }

func (c *countingTokens) Token(context.Context) (string, error) {
	c.n++
	return fmt.Sprintf("tok-%d", c.n), nil
}

type failingTokens struct{}

func (failingTokens) Token(context.Context) (string, error) {
	return "", errors.New("session expired")
}

// A token source is asked for a token on every request, so a short-lived
// browser session token can be renewed during a long apply.
func TestRequestsUseTokenSource(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	c, err := NewClient("", srv.URL, WithMaxRetries(0), WithTokenSource(&countingTokens{}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := c.Projects.List(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != "Bearer tok-1" || got[1] != "Bearer tok-2" {
		t.Fatalf("got %q", got)
	}
}

func TestTokenSourceErrorStopsTheRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("no request must be sent without a token")
	}))
	defer srv.Close()

	c, err := NewClient("", srv.URL, WithMaxRetries(0), WithTokenSource(failingTokens{}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Projects.List(context.Background())
	if err == nil || !strings.Contains(err.Error(), "session expired") {
		t.Fatalf("expected the token source error, got %v", err)
	}
}

func TestNewClientNeedsTokenOrTokenSource(t *testing.T) {
	if _, err := NewClient("", "https://api.example"); err == nil {
		t.Fatal("expected an error without token or token source")
	}
}
