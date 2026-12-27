package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tjhop/mcp-token-analyzer/pkg/analyzer"
	"github.com/tjhop/mcp-token-analyzer/pkg/config"
)

const (
	fixtureServerName   = "fixture-server"
	fixtureInstructions = "Use the query tool to evaluate expressions against the fixture backend."
)

// methodRecorder is server middleware that records every JSON-RPC method the
// server receives, so tests can assert on requests the client did not send.
type methodRecorder struct {
	mu      sync.Mutex
	methods []string
}

func (r *methodRecorder) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		r.mu.Lock()
		r.methods = append(r.methods, method)
		r.mu.Unlock()
		return next(ctx, method, req)
	}
}

func (r *methodRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.methods)
}

type queryInput struct {
	Query string `json:"query" jsonschema:"expression to evaluate"`
}

type queryOutput struct {
	Result string `json:"result"`
}

func addFixtureTool(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "query",
		Description: "Evaluate an expression against the fixture backend.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *mcp.CallToolRequest, queryInput) (*mcp.CallToolResult, queryOutput, error) {
		return nil, queryOutput{}, nil
	})
}

func readNothing(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	return &mcp.ReadResourceResult{}, nil
}

func addFixturePromptAndResources(s *mcp.Server) {
	s.AddPrompt(&mcp.Prompt{
		Name:        "summarize",
		Description: "Summarize recent activity.",
		Arguments: []*mcp.PromptArgument{
			{Name: "window", Description: "Lookback window, e.g. 1h.", Required: true},
		},
	}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{}, nil
	})
	s.AddResource(&mcp.Resource{
		Name:        "config",
		URI:         "file:///fixture/config.yaml",
		Description: "Active configuration.",
	}, readNothing)
	s.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "logs",
		URITemplate: "file:///fixture/logs/{name}",
		Description: "Log file by name.",
	}, readNothing)
}

func newFixtureServer() *mcp.Server {
	return mcp.NewServer(
		&mcp.Implementation{Name: fixtureServerName, Version: "v0.0.1"},
		&mcp.ServerOptions{Instructions: fixtureInstructions},
	)
}

// serveStateless serves s over stateless streamable HTTP, which go-sdk
// servers require to serve protocol 2026-07-28, until the test ends.
func serveStateless(t *testing.T, s *mcp.Server) *config.ServerConfig {
	t.Helper()
	return serveHTTP(t, s, true)
}

// serveHTTP serves s over streamable HTTP until the test ends. A stateful
// go-sdk server negotiates the legacy protocol.
func serveHTTP(t *testing.T, s *mcp.Server, stateless bool) *config.ServerConfig {
	t.Helper()
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: stateless},
	)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return &config.ServerConfig{Type: config.TransportHTTP, URL: ts.URL}
}

func newTestCounter(t *testing.T) *analyzer.TokenCounter {
	t.Helper()
	counter, err := analyzer.NewTokenCounter("gpt-4")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}
	return counter
}

// TestAnalyzeServer_StatelessHTTP drives the full analysis pipeline against a
// real SDK server in stateless streamable HTTP mode. Handshake and transport
// behavior are covered by the SDK's own tests; this covers what analyzeServer
// and analyzeClient do with the session.
func TestAnalyzeServer_StatelessHTTP(t *testing.T) {
	counter := newTestCounter(t)

	tests := []struct {
		name           string
		configuredName string
		register       func(*mcp.Server)
		wantName       string
		wantPrompts    int
		wantResources  int
	}{
		{
			name:           "all_components_adhoc",
			configuredName: "",
			register: func(s *mcp.Server) {
				addFixtureTool(s)
				addFixturePromptAndResources(s)
			},
			wantName:      fixtureServerName,
			wantPrompts:   1,
			wantResources: 2, // one resource, one template
		},
		{
			name:           "tools_only_configured_name",
			configuredName: "from-config",
			register:       addFixtureTool,
			wantName:       "from-config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFixtureServer()
			tt.register(s)
			rec := &methodRecorder{}
			s.AddReceivingMiddleware(rec.middleware)
			srv := serveStateless(t, s)

			// Bounded so a hung connect or teardown fails the test instead of
			// stalling the suite.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			result := analyzeServer(ctx, tt.configuredName, srv, "", counter)
			if result.Error != nil {
				t.Fatalf("analyzeServer returned error: %v", result.Error)
			}

			methods := rec.snapshot()

			// Guard that the fixture exercises the discover-based session, not
			// a fallback to the legacy initialize handshake.
			if !slices.Contains(methods, "server/discover") || slices.Contains(methods, "initialize") {
				t.Fatalf("expected a server/discover handshake without initialize, server received %v", methods)
			}

			if result.Name != tt.wantName {
				t.Errorf("Name = %q, want %q", result.Name, tt.wantName)
			}
			if want := counter.CountTokens(fixtureInstructions); result.InstructionTokens != want {
				t.Errorf("InstructionTokens = %d, want %d", result.InstructionTokens, want)
			}

			if len(result.ToolStats) != 1 {
				t.Fatalf("got %d tool stats, want 1", len(result.ToolStats))
			}
			tool := result.ToolStats[0]
			// A missing input schema still marshals to "null", one token.
			if tool.SchemaTokens <= 1 || tool.OutputSchemaTokens == 0 || tool.AnnotationsTokens == 0 {
				t.Errorf("expected schema, output schema and annotation tokens, got %+v", tool)
			}
			if result.TotalToolTokens.TotalTokens != tool.TotalTokens {
				t.Errorf("TotalToolTokens.TotalTokens = %d, want %d", result.TotalToolTokens.TotalTokens, tool.TotalTokens)
			}

			if len(result.PromptStats) != tt.wantPrompts {
				t.Errorf("got %d prompt stats, want %d", len(result.PromptStats), tt.wantPrompts)
			}
			if len(result.ResourceStats) != tt.wantResources {
				t.Errorf("got %d resource stats, want %d", len(result.ResourceStats), tt.wantResources)
			}

			// Components the server does not advertise must not be requested at
			// all; an empty result alone could also come from a failed request.
			listCalls := map[string]bool{
				"prompts/list":             tt.wantPrompts > 0,
				"resources/list":           tt.wantResources > 0,
				"resources/templates/list": tt.wantResources > 0,
			}
			for method, want := range listCalls {
				if got := slices.Contains(methods, method); got != want {
					t.Errorf("server received %s = %v, want %v (methods: %v)", method, got, want, methods)
				}
			}
		})
	}
}

// TestAnalyzeServer_ListFailure checks that a list failing part-way fails the
// server, keeps what was counted before the failure, and does not stop the
// lists after it.
func TestAnalyzeServer_ListFailure(t *testing.T) {
	const page2 = "page-2"
	errBackend := errors.New("backend unavailable")

	s := newFixtureServer()
	addFixtureTool(s)
	addFixturePromptAndResources(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "tools/list":
				// The real first page, pointing at a second page that fails.
				if req.GetParams().(*mcp.ListToolsParams).Cursor == page2 {
					return nil, errBackend
				}
				res, err := next(ctx, method, req)
				if err == nil {
					res.(*mcp.ListToolsResult).NextCursor = page2
				}
				return res, err
			case "resources/templates/list":
				return nil, errBackend
			}
			return next(ctx, method, req)
		}
	})
	srv := serveStateless(t, s)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	result := analyzeServer(ctx, "flaky", srv, "", newTestCounter(t))
	t.Logf("analyzeServer error: %v", result.Error)
	if result.Error == nil {
		t.Fatal("expected an error when a list fails")
	}
	for _, want := range []string{"listing tools", "listing resource templates", errBackend.Error()} {
		if !strings.Contains(result.Error.Error(), want) {
			t.Errorf("error %q does not mention %q", result.Error, want)
		}
	}

	if len(result.ToolStats) != 1 || result.TotalToolTokens.TotalTokens == 0 {
		t.Errorf("want the tool from the first page counted, got %d tool stats, %d tokens",
			len(result.ToolStats), result.TotalToolTokens.TotalTokens)
	}
	if len(result.PromptStats) != 1 {
		t.Errorf("got %d prompt stats, want 1 from the list after the failed one", len(result.PromptStats))
	}
	if len(result.ResourceStats) != 1 {
		t.Errorf("got %d resource stats, want only the resource, not the failed template", len(result.ResourceStats))
	}
}

// TestAnalyzeServer_UnimplementedList checks that a list the server answers
// with "method not found" counts as empty rather than failing the server.
// The resources capability covers both resources/list and
// resources/templates/list, and servers often implement only the first. The
// error reaches the client differently per protocol: in the response body on
// a legacy session, as an HTTP 404 carrying it on a 2026-07-28 one.
func TestAnalyzeServer_UnimplementedList(t *testing.T) {
	for _, tt := range []struct {
		name      string
		stateless bool
	}{
		{name: "legacy_stateful", stateless: false},
		{name: "stateless", stateless: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newFixtureServer()
			addFixtureTool(s)
			addFixturePromptAndResources(s)
			s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if method == "resources/templates/list" {
						return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Method not found"}
					}
					return next(ctx, method, req)
				}
			})
			srv := serveHTTP(t, s, tt.stateless)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var result *ServerResult
			stderr := captureOutput(t, &os.Stderr, func() {
				result = analyzeServer(ctx, "no-templates", srv, "", newTestCounter(t))
			})
			if result.Error != nil {
				t.Fatalf("analyzeServer error = %v, want nil for an unimplemented list", result.Error)
			}
			if len(result.ResourceStats) != 1 {
				t.Errorf("got %d resource stats, want the one resource", len(result.ResourceStats))
			}
			if !strings.Contains(stderr, "no-templates") || !strings.Contains(stderr, "resource templates") {
				t.Errorf("stderr %q does not name the server and the unimplemented list", stderr)
			}
		})
	}
}

// TestAnalyzeServer_RepeatedCursor checks that a prompts/list whose second
// page points back at itself fails fast. With a positive ttlMs the SDK serves
// the repeated page from its cache, which no deadline interrupts, so the
// analysis runs in a goroutine to turn a regression into a failure instead of
// a hang.
func TestAnalyzeServer_RepeatedCursor(t *testing.T) {
	const loopCursor = "loop"

	tests := []struct {
		name        string
		ttlMs       int
		loopPage    []*mcp.Prompt
		wantPrompts int
	}{
		{name: "uncached_page", ttlMs: 0, loopPage: []*mcp.Prompt{{Name: "looped"}}, wantPrompts: 2},
		{name: "cached_page", ttlMs: 60_000, loopPage: []*mcp.Prompt{{Name: "looped"}}, wantPrompts: 2},
		{name: "cached_empty_page", ttlMs: 60_000, wantPrompts: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFixtureServer()
			addFixturePromptAndResources(s)
			s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if method != "prompts/list" {
						return next(ctx, method, req)
					}
					if req.GetParams().(*mcp.ListPromptsParams).Cursor == loopCursor {
						return &mcp.ListPromptsResult{
							Prompts:    tt.loopPage,
							NextCursor: loopCursor,
							Cacheable:  mcp.Cacheable{TTLMs: tt.ttlMs},
						}, nil
					}
					res, err := next(ctx, method, req)
					if err == nil {
						res.(*mcp.ListPromptsResult).NextCursor = loopCursor
					}
					return res, err
				}
			})
			srv := serveStateless(t, s)
			counter := newTestCounter(t)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			done := make(chan *ServerResult, 1)
			go func() { done <- analyzeServer(ctx, "looping", srv, "", counter) }()

			var result *ServerResult
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("analyzeServer did not return; the repeated cursor was followed")
			}

			if !errors.Is(result.Error, errRepeatedCursor) {
				t.Fatalf("Error = %v, want %v", result.Error, errRepeatedCursor)
			}
			if len(result.PromptStats) != tt.wantPrompts {
				t.Errorf("got %d prompt stats, want %d (each page counted once)", len(result.PromptStats), tt.wantPrompts)
			}
		})
	}
}

// TestAnalyzeServer_NullEntries checks that null entries in the prompts,
// resources and resource templates lists are skipped with a warning naming
// the server and list. The SDK drops null tools itself, but passes these
// lists through as decoded.
func TestAnalyzeServer_NullEntries(t *testing.T) {
	s := newFixtureServer()
	addFixturePromptAndResources(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil {
				return res, err
			}
			switch r := res.(type) {
			case *mcp.ListPromptsResult:
				r.Prompts = append([]*mcp.Prompt{nil}, r.Prompts...)
			case *mcp.ListResourcesResult:
				r.Resources = append([]*mcp.Resource{nil}, r.Resources...)
			case *mcp.ListResourceTemplatesResult:
				r.ResourceTemplates = append([]*mcp.ResourceTemplate{nil}, r.ResourceTemplates...)
			}
			return res, nil
		}
	})
	srv := serveStateless(t, s)
	counter := newTestCounter(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var result *ServerResult
	stderr := captureOutput(t, &os.Stderr, func() {
		// No configured name, so the warnings must use the server-reported one.
		result = analyzeServer(ctx, "", srv, "", counter)
	})
	t.Logf("stderr:\n%s", stderr)

	if result.Error != nil {
		t.Fatalf("analyzeServer returned error: %v", result.Error)
	}
	if len(result.PromptStats) != 1 {
		t.Errorf("got %d prompt stats, want 1", len(result.PromptStats))
	}
	if len(result.ResourceStats) != 2 {
		t.Errorf("got %d resource stats, want 2 (one resource, one template)", len(result.ResourceStats))
	}
	for _, list := range []string{"prompts", "resources", "resource templates"} {
		want := fmt.Sprintf("%s returned 1 null %s", fixtureServerName, list)
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q", want)
		}
	}
}

// TestRun_ServerFlag checks that --server analyzes only the named server, and
// that an unsupported entry elsewhere in the config doesn't stop it.
func TestRun_ServerFlag(t *testing.T) {
	srv := serveStateless(t, newFixtureServer())
	path := filepath.Join(t.TempDir(), "mcp.json")
	data := fmt.Sprintf(`{"mcpServers": {
		"good": {"url": %q},
		"legacy": {"type": "sse", "url": "http://127.0.0.1:1/sse"}
	}}`, srv.URL)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	setVar(t, flagTokenizerModel, "gpt-4")
	setVar(t, flagConfigFile, path)

	for server, wantErr := range map[string]string{
		"good":    "",
		"legacy":  "unknown transport type",
		"missing": "not found in config",
		"":        "unknown transport type", // without --server, every entry counts
	} {
		setVar(t, flagServer, server)
		var err error
		out := captureOutput(t, &os.Stdout, func() { err = run(t.Context()) })
		if wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), wantErr) {
				t.Errorf("--server %q: err = %v, want one containing %q", server, err, wantErr)
			}
			continue
		}
		if err != nil || !strings.Contains(out, "good") || strings.Contains(out, "legacy") {
			t.Errorf("--server %q: err = %v, output:\n%s", server, err, out)
		}
	}
}

func TestAnalyzeServer_Timeout(t *testing.T) {
	orig := serverAnalysisTimeout
	serverAnalysisTimeout = 500 * time.Millisecond
	t.Cleanup(func() { serverAnalysisTimeout = orig })

	// Never answers a request, but accepts notifications as a real server
	// would; otherwise the SDK's best-effort notifications/cancelled waits
	// out its own timeout before the failed session closes. release frees
	// any handler whose client disconnect net/http has not noticed.
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err == nil && msg.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		ts.Close()
	})

	counter := newTestCounter(t)

	start := time.Now()
	srv := &config.ServerConfig{Type: config.TransportHTTP, URL: ts.URL}
	result := analyzeServer(t.Context(), "silent", srv, "", counter)
	elapsed := time.Since(start)
	t.Logf("analyzeServer returned after %v: %v", elapsed, result.Error)

	if result.Error == nil {
		t.Fatal("expected an error from a server that never answers")
	}
	// Far under the HTTP client's own timeout, so only the per-server bound
	// can explain a return this early.
	if elapsed > 10*time.Second {
		t.Errorf("analyzeServer returned after %v, want it bounded by serverAnalysisTimeout", elapsed)
	}
}
