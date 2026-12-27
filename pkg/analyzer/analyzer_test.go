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

	got, err := counter.AnalyzeResource(&mcp.Resource{
		Name: "docs", URI: "file:///test/{path}", Description: "Some docs",
	})
	if err != nil || got != want {
		t.Errorf("resource (err %v):\ngot  %+v\nwant %+v", err, got, want)
	}
	got, err = counter.AnalyzeResourceTemplate(&mcp.ResourceTemplate{
		Name: "docs", URITemplate: "file:///test/{path}", Description: "Some docs",
	})
	if err != nil || got != want {
		t.Errorf("resource template (err %v):\ngot  %+v\nwant %+v", err, got, want)
	}
}

func TestToolTokens_Add(t *testing.T) {
	a := ToolTokens{
		Name:               "a",
		NameTokens:         1,
		DescTokens:         2,
		SchemaTokens:       3,
		OutputSchemaTokens: 4,
		AnnotationsTokens:  5,
		TotalTokens:        15,
	}
	b := ToolTokens{
		Name:               "b",
		NameTokens:         10,
		DescTokens:         20,
		SchemaTokens:       30,
		OutputSchemaTokens: 40,
		AnnotationsTokens:  50,
		TotalTokens:        150,
	}

	a.Add(b)

	if a.NameTokens != 11 {
		t.Errorf("NameTokens = %d, want 11", a.NameTokens)
	}
	if a.DescTokens != 22 {
		t.Errorf("DescTokens = %d, want 22", a.DescTokens)
	}
	if a.SchemaTokens != 33 {
		t.Errorf("SchemaTokens = %d, want 33", a.SchemaTokens)
	}
	if a.OutputSchemaTokens != 44 {
		t.Errorf("OutputSchemaTokens = %d, want 44", a.OutputSchemaTokens)
	}
	if a.AnnotationsTokens != 55 {
		t.Errorf("AnnotationsTokens = %d, want 55", a.AnnotationsTokens)
	}
	if a.TotalTokens != 165 {
		t.Errorf("TotalTokens = %d, want 165", a.TotalTokens)
	}
	// Add should not modify the Name field.
	if a.Name != "a" {
		t.Errorf("Name = %q, want %q (should be unchanged)", a.Name, "a")
	}
}

func TestPromptTokens_Add(t *testing.T) {
	a := PromptTokens{
		Name:        "a",
		NameTokens:  1,
		DescTokens:  2,
		ArgsTokens:  3,
		TotalTokens: 6,
	}
	b := PromptTokens{
		Name:        "b",
		NameTokens:  10,
		DescTokens:  20,
		ArgsTokens:  30,
		TotalTokens: 60,
	}

	a.Add(b)

	if a.NameTokens != 11 {
		t.Errorf("NameTokens = %d, want 11", a.NameTokens)
	}
	if a.DescTokens != 22 {
		t.Errorf("DescTokens = %d, want 22", a.DescTokens)
	}
	if a.ArgsTokens != 33 {
		t.Errorf("ArgsTokens = %d, want 33", a.ArgsTokens)
	}
	if a.TotalTokens != 66 {
		t.Errorf("TotalTokens = %d, want 66", a.TotalTokens)
	}
	if a.Name != "a" {
		t.Errorf("Name = %q, want %q (should be unchanged)", a.Name, "a")
	}
}

func TestResourceTokens_Add(t *testing.T) {
	a := ResourceTokens{
		Name:        "a",
		NameTokens:  1,
		URITokens:   2,
		DescTokens:  3,
		TotalTokens: 6,
	}
	b := ResourceTokens{
		Name:        "b",
		NameTokens:  10,
		URITokens:   20,
		DescTokens:  30,
		TotalTokens: 60,
	}

	a.Add(b)

	if a.NameTokens != 11 {
		t.Errorf("NameTokens = %d, want 11", a.NameTokens)
	}
	if a.URITokens != 22 {
		t.Errorf("URITokens = %d, want 22", a.URITokens)
	}
	if a.DescTokens != 33 {
		t.Errorf("DescTokens = %d, want 33", a.DescTokens)
	}
	if a.TotalTokens != 66 {
		t.Errorf("TotalTokens = %d, want 66", a.TotalTokens)
	}
	if a.Name != "a" {
		t.Errorf("Name = %q, want %q (should be unchanged)", a.Name, "a")
	}
}

func TestNewTokenCounter_EncodingName(t *testing.T) {
	// The two encodings count this text differently.
	const text = "监控指标查询"
	counts := make(map[string]int)
	for _, name := range []string{"o200k_base", "gpt-4o", "gpt-4"} {
		counter, err := NewTokenCounter(name)
		if err != nil {
			t.Fatalf("NewTokenCounter(%q): %v", name, err)
		}
		counts[name] = counter.CountTokens(text)
	}
	if counts["o200k_base"] != counts["gpt-4o"] || counts["o200k_base"] == counts["gpt-4"] {
		t.Errorf("counts = %v, want o200k_base to match gpt-4o and not gpt-4", counts)
	}
}

func TestNewTokenCounter_InvalidModel(t *testing.T) {
	if _, err := NewTokenCounter("invalid-model-name-that-does-not-exist"); err == nil {
		t.Error("expected an error for an unknown model")
	}
}
