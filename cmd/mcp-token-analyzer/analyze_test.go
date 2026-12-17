package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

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

// TestAnalyzeServer_StatelessHTTP drives the full analysis pipeline against a
// real SDK server in stateless streamable HTTP mode, which go-sdk servers
// require to serve protocol 2026-07-28. Handshake and transport behavior are
// covered by the SDK's own tests; this covers what analyzeServer and
// analyzeClient do with the session.
func TestAnalyzeServer_StatelessHTTP(t *testing.T) {
	counter, err := analyzer.NewTokenCounter("gpt-4")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}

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
			s := mcp.NewServer(
				&mcp.Implementation{Name: fixtureServerName, Version: "v0.0.1"},
				&mcp.ServerOptions{Instructions: fixtureInstructions},
			)
			tt.register(s)
			rec := &methodRecorder{}
			s.AddReceivingMiddleware(rec.middleware)

			handler := mcp.NewStreamableHTTPHandler(
				func(*http.Request) *mcp.Server { return s },
				&mcp.StreamableHTTPOptions{Stateless: true},
			)
			ts := httptest.NewServer(handler)
			t.Cleanup(ts.Close)

			// Bounded so a hung connect or teardown fails the test instead of
			// stalling the suite.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			srv := &config.ServerConfig{Type: config.TransportHTTP, URL: ts.URL}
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

	counter, err := analyzer.NewTokenCounter("gpt-4")
	if err != nil {
		t.Fatalf("NewTokenCounter: %v", err)
	}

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
