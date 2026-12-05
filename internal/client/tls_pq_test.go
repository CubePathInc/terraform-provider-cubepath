package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The default HTTP client must negotiate the post-quantum hybrid key exchange.
// The server only accepts X25519MLKEM768, so the handshake fails if the
// binary was built with a Go line that disables it (go.mod below 1.24 sets
// GODEBUG tlsmlkem=0).
func TestDefaultClientNegotiatesMLKEM(t *testing.T) {
	var curve tls.CurveID
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		curve = r.TLS.CurveID
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	srv.TLS = &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}
	srv.StartTLS()
	defer srv.Close()

	c, err := NewClient("token", srv.URL, WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	// Trust the test certificate without touching the curve preferences.
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c.httpClient.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: pool}

	if _, err := c.Projects.List(context.Background()); err != nil {
		t.Fatalf("handshake against an ML-KEM only server failed: %v", err)
	}
	if curve != tls.X25519MLKEM768 {
		t.Fatalf("negotiated curve %v, want X25519MLKEM768", curve)
	}
}
