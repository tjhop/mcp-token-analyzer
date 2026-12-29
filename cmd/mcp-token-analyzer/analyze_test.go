package main

import (
	"context"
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

// addFixtureTools and addFixturePromptsAndResources register two of each
// component. The fixture server returns one item per page, so counting both
// takes following a cursor.
func addFixtureTools(s *mcp.Server) {
	for _, name := range []string{"query", "query_range"} {
		mcp.AddTool(s, &mcp.Tool{
			Name:        name,
			Description: "Evaluate an expression against the fixture backend.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(context.Context, *mcp.CallToolRequest, queryInput) (*mcp.CallToolResult, queryOutput, error) {
			return nil, queryOutput{}, nil
		})
	}
}

func readNothing(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	return &mcp.ReadResourceResult{}, nil
}

func addFixturePromptsAndResources(s *mcp.Server) {
	for _, name := range []string{"one", "two"} {
		s.AddPrompt(&mcp.Prompt{Name: name, Description: "Summarize recent activity."},
			func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{}, nil
			})
		s.AddResource(&mcp.Resource{Name: name, URI: "file:///fixture/" + name}, readNothing)
		s.AddResourceTemplate(&mcp.ResourceTemplate{Name: name, URITemplate: "file:///" + name + "/{file}"}, readNothing)
	}
}

func newFixtureServer() *mcp.Server {
	return mcp.NewServer(
		&mcp.Implementation{Name: fixtureServerName, Version: "v0.0.1"},
		&mcp.ServerOptions{Instructions: fixtureInstructions, PageSize: 1},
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

// analyze runs analyzeServer, bounded so that a hung connect or teardown fails
// the test instead of stalling the suite. It also returns the warnings printed.
func analyze(t *testing.T, name string, srv *config.ServerConfig) (result *ServerResult, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	counter := newTestCounter(t)
	stderr = captureOutput(t, &os.Stderr, func() {
		result = analyzeServer(ctx, name, srv, "", counter)
	})
	return result, stderr
}

// assertStats checks how many components of each kind were counted.
func assertStats(t *testing.T, r *ServerResult, tools, prompts, resources int) {
	t.Helper()
	if len(r.ToolStats) != tools || len(r.PromptStats) != prompts || len(r.ResourceStats) != resources {
		t.Errorf("counted %d tools, %d prompts, %d resources; want %d, %d, %d",
			len(r.ToolStats), len(r.PromptStats), len(r.ResourceStats), tools, prompts, resources)
	}
}

func newTestCounter(t *testing.T) *analyzer.TokenCounter {
	t.Helper()
	counter, err := analyzer.NewTokenCounter("gpt-4")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}
	return counter
}

// TestAnalyzeServer drives the full analysis against a real SDK server. The
// SDK's own tests cover the handshake and transport; this covers what
// analyzeServer does with the session.
func TestAnalyzeServer(t *testing.T) {
	counter := newTestCounter(t)

	t.Run("all_components_adhoc", func(t *testing.T) {
		s := newFixtureServer()
		addFixtureTools(s)
		addFixturePromptsAndResources(s)

		result, _ := analyze(t, "", serveStateless(t, s))
		if result.Error != nil {
			t.Fatalf("analyzeServer: %v", result.Error)
		}
		if result.Name != fixtureServerName {
			t.Errorf("Name = %q, want the server-reported %q", result.Name, fixtureServerName)
		}
		assertStats(t, result, 2, 2, 4) // two resources, two templates

		// A missing input schema still marshals to "null", one token.
		if tool := result.ToolStats[0]; tool.SchemaTokens <= 1 || tool.OutputSchemaTokens == 0 || tool.AnnotationsTokens == 0 {
			t.Errorf("expected schema, output schema and annotation tokens, got %+v", tool)
		}

		var tools, prompts, resources int
		for _, s := range result.ToolStats {
			tools += s.TotalTokens
		}
		for _, s := range result.PromptStats {
			prompts += s.TotalTokens
		}
		for _, s := range result.ResourceStats {
			resources += s.TotalTokens
		}
		for _, total := range []struct {
			name      string
			got, want int
		}{
			{"instruction", result.InstructionTokens, counter.CountTokens(fixtureInstructions)},
			{"tool", result.ToolTokens, tools},
			{"prompt", result.PromptTokens, prompts},
			{"resource", result.ResourceTokens, resources},
		} {
			if total.got != total.want {
				t.Errorf("%s tokens = %d, want %d", total.name, total.got, total.want)
			}
		}
	})

	t.Run("tools_only_configured_name", func(t *testing.T) {
		s := newFixtureServer()
		addFixtureTools(s)
		rec := &methodRecorder{}
		s.AddReceivingMiddleware(rec.middleware)

		result, _ := analyze(t, "from-config", serveStateless(t, s))
		if result.Error != nil {
			t.Fatalf("analyzeServer: %v", result.Error)
		}
		if result.Name != "from-config" {
			t.Errorf("Name = %q, want the configured name", result.Name)
		}
		assertStats(t, result, 2, 0, 0)

		methods := rec.snapshot()
		// Guards the fixture: without this, a fallback to the legacy
		// handshake would go unnoticed.
		if !slices.Contains(methods, "server/discover") || slices.Contains(methods, "initialize") {
			t.Errorf("want a server/discover handshake without initialize, server received %v", methods)
		}
		// Lists the server does not advertise must not be requested at all; an
		// empty result alone could also come from a failed request.
		for _, method := range methods {
			if strings.HasPrefix(method, "prompts/") || strings.HasPrefix(method, "resources/") {
				t.Errorf("server received %s, which it does not advertise", method)
			}
		}
	})
}

// TestAnalyzeServer_NoCapabilities checks that a server that leaves out the
// required capabilities field counts as having no components.
func TestAnalyzeServer_NoCapabilities(t *testing.T) {
	s := newFixtureServer()
	addFixtureTools(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if r, ok := res.(*mcp.DiscoverResult); ok {
				r.Capabilities = nil
			}
			return res, err
		}
	})

	result, _ := analyze(t, "bare", serveStateless(t, s))
	if result.Error != nil || result.InstructionTokens == 0 {
		t.Errorf("err = %v, %d instruction tokens; want only the instructions counted", result.Error, result.InstructionTokens)
	}
	assertStats(t, result, 0, 0, 0)
}

// TestAnalyzeServer_ListFailure checks that a list failing part-way fails the
// server, keeps what was counted before the failure, and does not stop the
// lists after it.
func TestAnalyzeServer_ListFailure(t *testing.T) {
	errBackend := errors.New("backend unavailable")

	s := newFixtureServer()
	addFixtureTools(s)
	addFixturePromptsAndResources(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "resources/templates/list":
				return nil, errBackend
			case "resources/list":
				if req.GetParams().(*mcp.ListResourcesParams).Cursor != "" {
					return nil, errBackend
				}
			case "tools/list":
				if req.GetParams().(*mcp.ListToolsParams).Cursor != "" {
					return nil, errBackend
				}
			}
			return next(ctx, method, req)
		}
	})

	result, _ := analyze(t, "flaky", serveStateless(t, s))
	if result.Error == nil {
		t.Fatal("expected an error when a list fails")
	}
	for _, want := range []string{"listing tools", "listing resources", "listing resource templates", errBackend.Error()} {
		if !strings.Contains(result.Error.Error(), want) {
			t.Errorf("error %q does not mention %q", result.Error, want)
		}
	}
	assertStats(t, result, 1, 2, 1) // the first page of tools and resources, and both prompts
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
			addFixturePromptsAndResources(s)
			s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if method == "resources/templates/list" {
						return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Method not found"}
					}
					return next(ctx, method, req)
				}
			})

			result, stderr := analyze(t, "no-templates", serveHTTP(t, s, tt.stateless))
			if result.Error != nil {
				t.Fatalf("analyzeServer error = %v, want nil for an unimplemented list", result.Error)
			}
			assertStats(t, result, 0, 2, 2)
			if !strings.Contains(stderr, "no-templates") || !strings.Contains(stderr, "resource templates") {
				t.Errorf("stderr %q does not name the server and the unimplemented list", stderr)
			}
		})
	}
}

// TestAnalyzeServer_RepeatedCursor checks that a prompts/list whose second
// page points back at itself fails instead of looping. With a positive ttlMs
// the SDK serves the repeated page from its cache, which no deadline
// interrupts, so the analysis runs in a goroutine to turn a regression into a
// failure instead of a hang. TestListAll covers the other ways to repeat one.
func TestAnalyzeServer_RepeatedCursor(t *testing.T) {
	const loopCursor = "loop"

	s := newFixtureServer()
	addFixturePromptsAndResources(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if p, ok := req.GetParams().(*mcp.ListPromptsParams); ok && p.Cursor == loopCursor {
				return &mcp.ListPromptsResult{NextCursor: loopCursor, Cacheable: mcp.Cacheable{TTLMs: 60_000}}, nil
			}
			res, err := next(ctx, method, req)
			if r, ok := res.(*mcp.ListPromptsResult); ok {
				r.NextCursor = loopCursor
			}
			return res, err
		}
	})
	srv := serveStateless(t, s)
	counter := newTestCounter(t)

	done := make(chan *ServerResult, 1)
	go func() { done <- analyzeServer(t.Context(), "looping", srv, "", counter) }()

	select {
	case result := <-done:
		if !errors.Is(result.Error, errRepeatedCursor) {
			t.Errorf("Error = %v, want %v", result.Error, errRepeatedCursor)
		}
		assertStats(t, result, 0, 1, 4) // the first page of prompts
	case <-time.After(10 * time.Second):
		t.Fatal("analyzeServer did not return; the repeated cursor was followed")
	}
}

// TestAnalyzeServer_NullEntries checks that null list entries are skipped with
// a warning naming the server and list. The SDK drops null tools itself, but
// passes the other lists through as decoded.
func TestAnalyzeServer_NullEntries(t *testing.T) {
	s := newFixtureServer()
	addFixturePromptsAndResources(s)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			switch r := res.(type) {
			case *mcp.ListPromptsResult:
				r.Prompts = append([]*mcp.Prompt{nil}, r.Prompts...)
			case *mcp.ListResourcesResult:
				r.Resources = append([]*mcp.Resource{nil}, r.Resources...)
			case *mcp.ListResourceTemplatesResult:
				r.ResourceTemplates = append([]*mcp.ResourceTemplate{nil}, r.ResourceTemplates...)
			}
			return res, err
		}
	})

	// No configured name, so the warnings must use the server-reported one.
	result, stderr := analyze(t, "", serveStateless(t, s))
	if result.Error != nil {
		t.Fatalf("analyzeServer: %v", result.Error)
	}
	assertStats(t, result, 0, 2, 4)
	for _, list := range []string{"prompts", "resources", "resource templates"} {
		if want := fmt.Sprintf("%s returned 2 null %s", fixtureServerName, list); !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
}

// TestRunAnalysis checks that a failed server is reported, sets the exit error
// and stays out of the totals.
func TestRunAnalysis(t *testing.T) {
	good := newFixtureServer()
	bad := newFixtureServer()
	addFixtureTools(bad)
	bad.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				return nil, errors.New("backend unavailable")
			}
			return next(ctx, method, req)
		}
	})
	cfg := &config.Config{MCPServers: map[string]*config.ServerConfig{
		"good": serveStateless(t, good),
		"bad":  serveStateless(t, bad),
	}}
	counter := newTestCounter(t)
	limit := counter.CountTokens(fixtureInstructions) // the good server's only tokens
	setVar(t, flagContextLimit, limit)

	var err error
	out := captureOutput(t, &os.Stdout, func() { err = runAnalysis(t.Context(), cfg, "", counter) })
	if err == nil || !strings.Contains(err.Error(), "1 of 2 servers failed") {
		t.Errorf("err = %v, want 1 of 2 servers failed", err)
	}
	if !strings.Contains(out, "ERROR") || !strings.Contains(out, "backend unavailable") {
		t.Errorf("summary does not show the failure:\n%s", out)
	}
	// Both servers have the same instructions, so counting the failed one
	// would double this.
	if want := fmt.Sprintf("%d / %d (100.0%%)", limit, limit); !strings.Contains(out, want) {
		t.Errorf("want the failed server left out of the totals (%s):\n%s", want, out)
	}
}

// TestRunAnalysis_Detail checks when the detail tables are shown, and that
// servers are listed by name.
func TestRunAnalysis_Detail(t *testing.T) {
	s := newFixtureServer()
	addFixtureTools(s)
	srv := serveStateless(t, s)
	counter := newTestCounter(t)

	for _, tt := range []struct {
		servers []string
		detail  bool
		want    bool
	}{
		{servers: []string{"one"}, want: true},
		{servers: []string{"one", "three", "two"}, want: false},
		{servers: []string{"one", "three", "two"}, detail: true, want: true},
	} {
		setVar(t, flagDetail, tt.detail)
		cfg := &config.Config{MCPServers: map[string]*config.ServerConfig{}}
		for _, name := range tt.servers {
			cfg.MCPServers[name] = srv
		}

		var err error
		out := captureOutput(t, &os.Stdout, func() { err = runAnalysis(t.Context(), cfg, "", counter) })
		if err != nil {
			t.Fatalf("runAnalysis: %v", err)
		}
		if strings.Contains(out, "Context Usage") {
			t.Errorf("context usage shown without --limit:\n%s", out)
		}
		if got := strings.Contains(out, "Tool Analysis"); got != tt.want {
			t.Errorf("%d servers, --detail=%t: detail tables shown = %t, want %t", len(tt.servers), tt.detail, got, tt.want)
		}

		_, summary, _ := strings.Cut(out, "Token Analysis Summary")
		var names []string
		for _, row := range tableRows(summary) {
			names = append(names, strings.Fields(row)[0])
		}
		if want := slices.Concat([]string{"MCP"}, tt.servers, []string{"TOTAL"}); !slices.Equal(names, want) {
			t.Errorf("summary rows = %q, want %q", names, want)
		}
	}
}

// TestRun_ServerFlag checks that --server analyzes only the named server, and
// that an unsupported entry elsewhere in the config doesn't stop it.
func TestRun_ServerFlag(t *testing.T) {
	srv := serveStateless(t, newFixtureServer())
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(filepath.Join(dir, "good.env"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"mcpServers": {
		"good": {"url": %q, "envFile": "good.env"},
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

// TestAnalyzeServer_Timeout runs a healthy server under a budget that is
// already spent, so only the per-server bound can explain a failure.
func TestAnalyzeServer_Timeout(t *testing.T) {
	setVar(t, &serverAnalysisTimeout, time.Nanosecond)

	result, _ := analyze(t, "slow", serveStateless(t, newFixtureServer()))
	if !errors.Is(result.Error, context.DeadlineExceeded) || result.Name != "slow" {
		t.Errorf("%s: Error = %v, want slow: %v", result.Name, result.Error, context.DeadlineExceeded)
	}
}
