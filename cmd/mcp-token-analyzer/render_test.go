package main

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/tjhop/mcp-token-analyzer/pkg/analyzer"
)

// captureOutput redirects *f (os.Stdout or os.Stderr) while fn runs and
// returns what was written to it.
func captureOutput(t *testing.T, f **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()

	orig := *f
	*f = w
	defer func() { *f = orig }()

	// Drain concurrently so output larger than the pipe buffer can't block fn.
	out := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		out <- string(b)
	}()

	fn()
	w.Close()
	return <-out
}

// tableRows returns the text of each table row in out, without the borders.
func tableRows(out string) []string {
	var rows []string
	for line := range strings.Lines(out) {
		if strings.Contains(line, "│") {
			rows = append(rows, strings.Join(strings.Fields(strings.ReplaceAll(line, "│", " ")), " "))
		}
	}
	return rows
}

func TestRender(t *testing.T) {
	results := []*ServerResult{
		{
			Name: "alpha", InstructionTokens: 1000, ToolTokens: 200, PromptTokens: 30, ResourceTokens: 4,
			ToolStats: []analyzer.ToolTokens{
				{Name: "small", NameTokens: 1, DescTokens: 2, SchemaTokens: 3, OutputSchemaTokens: 4, AnnotationsTokens: 5, TotalTokens: 15},
				{Name: "large", NameTokens: 11, DescTokens: 12, SchemaTokens: 13, OutputSchemaTokens: 14, AnnotationsTokens: 15, TotalTokens: 65},
			},
			PromptStats:   []analyzer.PromptTokens{{Name: "ask", NameTokens: 1, DescTokens: 2, ArgsTokens: 3, TotalTokens: 6}},
			ResourceStats: []analyzer.ResourceTokens{{Name: "docs", NameTokens: 1, URITokens: 2, DescTokens: 3, TotalTokens: 6}},
		},
		{
			// Failed part-way: in the detail tables, but not in the totals.
			Name: "broken", Error: errors.New("backend unavailable"), ToolTokens: 50,
			ToolStats: []analyzer.ToolTokens{{Name: "counted", NameTokens: 50, TotalTokens: 50}},
		},
		{Name: "gamma", InstructionTokens: 1000, ToolTokens: 200, PromptTokens: 30, ResourceTokens: 4},
	}

	for _, tt := range []struct {
		name   string
		render func([]*ServerResult)
		want   []string
	}{
		{"detail", renderDetailTables, []string{
			"Server Tool Name Desc Schema Output Annot. Total",
			"alpha large 11 12 13 14 15 65",
			"broken counted 50 0 0 0 0 50",
			"alpha small 1 2 3 4 5 15",
			"Server Prompt Name Desc Args Total",
			"alpha ask 1 2 3 6",
			"Server Resource Name URI Desc Total",
			"alpha docs 1 2 3 6",
		}},
		{"summary", renderSummary, []string{
			"MCP Server Instructions Tools Prompts Resources Total Tokens",
			"alpha 1,000 200 30 4 1,234",
			"broken ERROR backend unavailable",
			"gamma 1,000 200 30 4 1,234",
			"TOTAL 2,000 400 60 8 2,468",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tableRows(captureOutput(t, &os.Stdout, func() { tt.render(results) }))
			if !slices.Equal(got, tt.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}
