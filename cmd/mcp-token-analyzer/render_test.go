package main

import (
	"io"
	"os"
	"testing"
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
