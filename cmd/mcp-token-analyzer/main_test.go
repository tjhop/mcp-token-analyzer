package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tjhop/mcp-token-analyzer/pkg/config"
)

func TestServerResult_TotalTokens(t *testing.T) {
	r := ServerResult{InstructionTokens: 100, ToolTokens: 200, PromptTokens: 150, ResourceTokens: 75}
	if got := r.TotalTokens(); got != 525 {
		t.Errorf("TotalTokens() = %d, want 525", got)
	}
}

func TestResolveServerName(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		serverInfo *mcp.Implementation
		want       string
	}{
		{"configured_wins", "configured", &mcp.Implementation{Name: "reported"}, "configured"},
		{"reported", "", &mcp.Implementation{Name: "reported"}, "reported"},
		{"no_server_info", "", nil, unknownServerName},
		{"empty_reported_name", "", &mcp.Implementation{}, unknownServerName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveServerName(tt.configured, tt.serverInfo); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildConfigFromFlags(t *testing.T) {
	for _, tt := range []struct {
		transport, command, url string
		want                    *config.ServerConfig // nil if an error is expected
	}{
		{transport: "stdio", command: "npx -y srv", want: &config.ServerConfig{Command: "npx", Args: []string{"-y", "srv"}}},
		{transport: "stdio", command: " "},
		{transport: "http", url: "http://localhost/mcp", want: &config.ServerConfig{URL: "http://localhost/mcp"}},
		{transport: "streamable-http", url: "http://localhost/mcp", want: &config.ServerConfig{URL: "http://localhost/mcp"}},
		{transport: "http"},
	} {
		setVar(t, flagMCPTransport, tt.transport)
		setVar(t, flagMCPCommand, tt.command)
		setVar(t, flagMCPURL, tt.url)
		cfg, err := buildConfigFromFlags()
		if (err != nil) != (tt.want == nil) {
			t.Errorf("%+v: err = %v", tt, err)
		} else if err == nil && !reflect.DeepEqual(cfg.MCPServers[""], tt.want) {
			t.Errorf("%+v: got %+v", tt, cfg.MCPServers[""])
		}
	}
}

// setVar sets a flag or package variable until the test ends.
func setVar[T any](t *testing.T, v *T, value T) {
	t.Helper()
	orig := *v
	*v = value
	t.Cleanup(func() { *v = orig })
}

func TestListAll(t *testing.T) {
	type page struct {
		names []string
		next  string
		err   error
	}
	errBackend := errors.New("backend unavailable")

	tests := []struct {
		name      string
		pages     map[string]page // keyed by the cursor that requests them
		wantNames []string
		wantErr   error
	}{
		{
			name: "follows_cursors_to_the_end",
			pages: map[string]page{
				"":   {names: []string{"a"}, next: "c1"},
				"c1": {names: []string{"b"}, next: "c2"},
				"c2": {names: []string{"c"}},
			},
			wantNames: []string{"a", "b", "c"},
		},
		{
			name: "keeps_items_before_an_error",
			pages: map[string]page{
				"":   {names: []string{"a"}, next: "c1"},
				"c1": {err: errBackend},
			},
			wantNames: []string{"a"},
			wantErr:   errBackend,
		},
		{
			// Over HTTP, the SDK joins the server's error with one of its own.
			name: "method_not_found_joined_with_another_code",
			pages: map[string]page{
				"": {err: errors.Join(&jsonrpc.Error{Code: jsonrpc.CodeInternalError}, errMethodNotFound)},
			},
		},
		{
			// Only on the first page does it mean the list is unimplemented.
			name: "method_not_found_on_a_later_page",
			pages: map[string]page{
				"":   {names: []string{"a"}, next: "c1"},
				"c1": {err: errMethodNotFound},
			},
			wantNames: []string{"a"},
			wantErr:   errMethodNotFound,
		},
		{
			name: "page_repeats_its_own_cursor",
			pages: map[string]page{
				"":     {names: []string{"a"}, next: "loop"},
				"loop": {names: []string{"b"}, next: "loop"},
			},
			wantNames: []string{"a", "b"},
			wantErr:   errRepeatedCursor,
		},
		{
			name: "cursors_cycle",
			pages: map[string]page{
				"":   {names: []string{"a"}, next: "c1"},
				"c1": {names: []string{"b"}, next: "c2"},
				"c2": {names: []string{"c"}, next: "c1"},
			},
			wantNames: []string{"a", "b", "c"},
			wantErr:   errRepeatedCursor,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Fails the listing instead of looping if listAll misses a repeat.
			const maxFetches = 10
			var fetches int
			fetch := func(_ context.Context, cursor string) ([]*mcp.Prompt, string, error) {
				if fetches++; fetches > maxFetches {
					return nil, "", fmt.Errorf("fetched more than %d pages", maxFetches)
				}
				p, ok := tt.pages[cursor]
				if !ok {
					return nil, "", fmt.Errorf("unexpected cursor %q", cursor)
				}
				items := make([]*mcp.Prompt, 0, len(p.names))
				for _, name := range p.names {
					items = append(items, &mcp.Prompt{Name: name})
				}
				return items, p.next, p.err
			}

			items, err := listAll(t.Context(), "test-server", "prompts", fetch)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "listing prompts") {
				t.Errorf("err %q does not name the list", err)
			}
			var names []string
			for _, item := range items {
				names = append(names, item.Name)
			}
			if !slices.Equal(names, tt.wantNames) {
				t.Errorf("items = %v, want %v", names, tt.wantNames)
			}
		})
	}
}
