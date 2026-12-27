package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tjhop/mcp-token-analyzer/pkg/analyzer"
)

func TestServerResult_TotalTokens(t *testing.T) {
	tests := []struct {
		name   string
		result ServerResult
		want   int
	}{
		{
			name:   "empty_result",
			result: ServerResult{},
			want:   0,
		},
		{
			name: "only_instructions",
			result: ServerResult{
				InstructionTokens: 100,
			},
			want: 100,
		},
		{
			name: "only_tools",
			result: ServerResult{
				TotalToolTokens: analyzer.ToolTokens{TotalTokens: 200},
			},
			want: 200,
		},
		{
			name: "only_prompts",
			result: ServerResult{
				TotalPromptTokens: analyzer.PromptTokens{TotalTokens: 150},
			},
			want: 150,
		},
		{
			name: "only_resources",
			result: ServerResult{
				TotalResourceTokens: analyzer.ResourceTokens{TotalTokens: 75},
			},
			want: 75,
		},
		{
			name: "all_components",
			result: ServerResult{
				InstructionTokens:   100,
				TotalToolTokens:     analyzer.ToolTokens{TotalTokens: 200},
				TotalPromptTokens:   analyzer.PromptTokens{TotalTokens: 150},
				TotalResourceTokens: analyzer.ResourceTokens{TotalTokens: 75},
			},
			want: 525,
		},
		{
			name: "realistic_values",
			result: ServerResult{
				Name:                "test-server",
				InstructionTokens:   50,
				TotalToolTokens:     analyzer.ToolTokens{Name: "TOTAL", TotalTokens: 1500},
				TotalPromptTokens:   analyzer.PromptTokens{Name: "TOTAL", TotalTokens: 300},
				TotalResourceTokens: analyzer.ResourceTokens{Name: "TOTAL", TotalTokens: 250},
			},
			want: 2100,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.result.TotalTokens(); got != tt.want {
				t.Errorf("ServerResult.TotalTokens() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestResolveServerName(t *testing.T) {
	tests := []struct {
		name           string
		configuredName string
		serverInfo     *mcp.Implementation
		want           string
	}{
		{
			name:           "configured_name_only",
			configuredName: "my-server",
			serverInfo:     nil,
			want:           "my-server",
		},
		{
			name:           "configured_name_takes_precedence",
			configuredName: "configured",
			serverInfo:     &mcp.Implementation{Name: "server-reported"},
			want:           "configured",
		},
		{
			name:           "serverinfo_name_when_no_configured",
			configuredName: "",
			serverInfo:     &mcp.Implementation{Name: "server-reported"},
			want:           "server-reported",
		},
		{
			name:           "serverinfo_with_version",
			configuredName: "",
			serverInfo:     &mcp.Implementation{Name: "my-mcp-server", Version: "1.0.0"},
			want:           "my-mcp-server",
		},
		{
			name:           "both_empty_returns_unknown",
			configuredName: "",
			serverInfo:     nil,
			want:           unknownServerName,
		},
		{
			name:           "serverinfo_with_empty_name_falls_through",
			configuredName: "",
			serverInfo:     &mcp.Implementation{Name: "", Version: "1.0.0"},
			want:           unknownServerName,
		},
		{
			name:           "configured_empty_string_uses_serverinfo",
			configuredName: "",
			serverInfo:     &mcp.Implementation{Name: "fallback-name"},
			want:           "fallback-name",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveServerName(tt.configuredName, tt.serverInfo); got != tt.want {
				t.Errorf("resolveServerName(%q, %v) = %q, want %q", tt.configuredName, tt.serverInfo, got, tt.want)
			}
		})
	}
}

func TestBuildConfigFromFlags_BlankCommand(t *testing.T) {
	setVar(t, flagMCPTransport, "stdio")
	setVar(t, flagMCPCommand, " ")
	if _, err := buildConfigFromFlags(); err == nil {
		t.Error("expected an error for a blank --mcp.command")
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
