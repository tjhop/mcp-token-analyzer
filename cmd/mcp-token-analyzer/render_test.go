package main

import (
	"errors"
	"io"
	"os"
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

func TestRenderDetailTables_FailedServerKeepsCountedItems(t *testing.T) {
	results := []*ServerResult{{
		Name:      "flaky",
		Error:     errors.New("listing prompts: backend unavailable"),
		ToolStats: []analyzer.ToolTokens{{Name: "counted_tool", NameTokens: 2, TotalTokens: 2}},
	}}

	out := captureOutput(t, &os.Stdout, func() { renderDetailTables(results) })
	if !strings.Contains(out, "counted_tool") {
		t.Errorf("detail tables omit the tool counted before the failure:\n%s", out)
	}
}
