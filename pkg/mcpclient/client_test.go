package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tjhop/mcp-token-analyzer/pkg/config"
)

// mockRoundTripper captures the request it receives for inspection.
type mockRoundTripper struct {
	received *http.Request
}

func (m *mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	m.received = req
	return &http.Response{StatusCode: http.StatusOK}, nil
}

func TestHeaderRoundTripper(t *testing.T) {
	mock := &mockRoundTripper{}
	rt := &headerRoundTripper{base: mock, headers: map[string]string{
		"content-type": "text/plain", // matched case-insensitively
		"X-Api-Key":    "config",
	}}

	req := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
	req.Header.Set("Content-Type", "application/json")
	if _, err := rt.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}

	if got := mock.received.Header.Values("Content-Type"); !slices.Equal(got, []string{"application/json"}) {
		t.Errorf("Content-Type = %q, want only the SDK's value", got)
	}
	if got := mock.received.Header.Get("X-Api-Key"); got != "config" {
		t.Errorf("X-Api-Key = %q, want the configured value", got)
	}
	if req.Header.Get("X-Api-Key") != "" {
		t.Error("the original request was modified; a RoundTripper must not do that")
	}
}

// TestConnect_HTTPHeaders checks that a configured header reaches every
// request, and that configuring ones the transport sets doesn't break the
// session.
func TestConnect_HTTPHeaders(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "v0.0.1"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	var requests, authorized atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") == "Bearer token123" {
			authorized.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), defaultHTTPTimeout)
	defer cancel()

	session, err := Connect(ctx, &config.ServerConfig{Type: config.TransportHTTP, URL: ts.URL, Headers: map[string]string{
		"Authorization": "Bearer token123",
		"Accept":        "text/html",
		"content-type":  "text/plain",
	}}, "")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	session.Close()

	if requests.Load() == 0 || authorized.Load() != requests.Load() {
		t.Errorf("%d of %d requests carried the configured Authorization", authorized.Load(), requests.Load())
	}
}

// TestConnect_CrossOriginRedirect checks that the SDK's redirect policy
// stays in force, which it doesn't if the http.Client it is given sets its own
// CheckRedirect. headerRoundTripper adds the configured headers on every hop,
// so following a redirect to another origin would leak them.
func TestConnect_CrossOriginRedirect(t *testing.T) {
	var followed atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		followed.Store(true)
	}))
	defer other.Close()
	endpoint := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer endpoint.Close()

	ctx, cancel := context.WithTimeout(context.Background(), defaultHTTPTimeout)
	defer cancel()

	srv := &config.ServerConfig{Type: config.TransportHTTP, URL: endpoint.URL, Headers: map[string]string{"Authorization": "Bearer token123"}}
	if _, err := Connect(ctx, srv, ""); err == nil {
		t.Error("expected an error for a redirect to another origin")
	}
	if followed.Load() {
		t.Error("the redirect was followed to another origin")
	}
}
