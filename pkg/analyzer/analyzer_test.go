package analyzer

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestCounter(t *testing.T) *TokenCounter {
	t.Helper()
	counter, err := NewTokenCounter("gpt-4")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}
	return counter
}

func TestAnalyzeTool(t *testing.T) {
	got, err := newTestCounter(t).AnalyzeTool(&mcp.Tool{
		Name:         "test-tool",
		Description:  "A test tool description",
		InputSchema:  map[string]any{"type": "object", "properties": map[string]any{"param1": map[string]any{"type": "string"}}},
		OutputSchema: map[string]any{"type": "object"},
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true},
	})
	if err != nil {
		t.Fatalf("AnalyzeTool: %v", err)
	}
	want := ToolTokens{Name: "test-tool", NameTokens: 2, DescTokens: 4, SchemaTokens: 15, OutputSchemaTokens: 5, AnnotationsTokens: 13, TotalTokens: 39}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// TestAnalyzeTool_OptionalParts checks that an output schema or annotations
// the tool doesn't have cost nothing, rather than the one token of a "null".
func TestAnalyzeTool_OptionalParts(t *testing.T) {
	got, err := newTestCounter(t).AnalyzeTool(&mcp.Tool{Name: "query", InputSchema: map[string]any{}})
	want := ToolTokens{Name: "query", NameTokens: 1, SchemaTokens: 1, TotalTokens: 2}
	if err != nil || got != want {
		t.Errorf("AnalyzeTool (err %v):\ngot  %+v\nwant %+v", err, got, want)
	}
}

func TestAnalyzePrompt(t *testing.T) {
	got, err := newTestCounter(t).AnalyzePrompt(&mcp.Prompt{
		Name:        "test-prompt",
		Description: "A test prompt description",
		Arguments:   []*mcp.PromptArgument{{Name: "arg1", Description: "An argument", Required: true}},
	})
	if err != nil {
		t.Fatalf("AnalyzePrompt: %v", err)
	}
	want := PromptTokens{Name: "test-prompt", NameTokens: 3, DescTokens: 4, ArgsTokens: 16, TotalTokens: 23}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestAnalyzeResource(t *testing.T) {
	counter := newTestCounter(t)
	want := ResourceTokens{Name: "docs", NameTokens: 1, URITokens: 6, DescTokens: 2, TotalTokens: 9}

	got := counter.AnalyzeResource(&mcp.Resource{
		Name: "docs", URI: "file:///test/{path}", Description: "Some docs",
	})
	if got != want {
		t.Errorf("resource:\ngot  %+v\nwant %+v", got, want)
	}
	got = counter.AnalyzeResourceTemplate(&mcp.ResourceTemplate{
		Name: "docs", URITemplate: "file:///test/{path}", Description: "Some docs",
	})
	if got != want {
		t.Errorf("resource template:\ngot  %+v\nwant %+v", got, want)
	}
}

func TestNewTokenCounter_EncodingName(t *testing.T) {
	// The two encodings count this text differently.
	const text = "监控指标查询"
	counts := make(map[string]int)
	for _, name := range []string{"o200k_base", "gpt-4o", "gpt-4", ""} {
		counter, err := NewTokenCounter(name)
		if err != nil {
			t.Fatalf("NewTokenCounter(%q): %v", name, err)
		}
		counts[name] = counter.CountTokens(text)
	}
	if counts["o200k_base"] != counts["gpt-4o"] || counts["o200k_base"] == counts["gpt-4"] || counts[""] != counts["gpt-4"] {
		t.Errorf("counts = %v, want o200k_base to match gpt-4o, and the default to match gpt-4 only", counts)
	}
}

func TestNewTokenCounter_InvalidModel(t *testing.T) {
	if _, err := NewTokenCounter("invalid-model-name-that-does-not-exist"); err == nil {
		t.Error("expected an error for an unknown model")
	}
}
