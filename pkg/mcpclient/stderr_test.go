package mcpclient

import (
	"fmt"
	"strings"
	"testing"
)

func TestTailWriter(t *testing.T) {
	const size = 64

	write := func(t *testing.T, w *tailWriter, s string) {
		t.Helper()
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%d bytes) = %d, %v; want %d, nil", len(s), n, err, len(s))
		}
		if len(w.buf) > size {
			t.Fatalf("kept %d bytes, limit %d", len(w.buf), size)
		}
	}

	t.Run("under_limit", func(t *testing.T) {
		w := newTailWriter(size)
		write(t, w, "starting\n")
		write(t, w, "fatal: no config\n")
		if got, want := w.String(), "starting\nfatal: no config"; got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	})

	t.Run("many_lines", func(t *testing.T) {
		w := newTailWriter(size)
		for i := range 20 {
			write(t, w, fmt.Sprintf("log line %02d\n", i))
		}
		got := w.String()
		if !strings.HasPrefix(got, "...\n") || !strings.HasSuffix(got, "log line 19") {
			t.Fatalf("String() = %q, want the last lines after a ... marker", got)
		}
		// Every kept line is whole, including the first.
		for _, line := range strings.Split(strings.TrimPrefix(got, "...\n"), "\n") {
			if len(line) != len("log line 00") || !strings.HasPrefix(line, "log line ") {
				t.Errorf("partial line %q in %q", line, got)
			}
		}
	})

	t.Run("one_write_over_limit", func(t *testing.T) {
		w := newTailWriter(size)
		write(t, w, "early\n")
		write(t, w, strings.Repeat("x", 2*size)+"\nfatal: boom\n")
		if got, want := w.String(), "...\nfatal: boom"; got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	})

	t.Run("single_long_line", func(t *testing.T) {
		w := newTailWriter(size)
		write(t, w, strings.Repeat("y", 3*size)+"\n")
		if got, want := w.String(), "...\n"+strings.Repeat("y", size-1); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	})

	t.Run("nil", func(t *testing.T) {
		var w *tailWriter
		if got := w.String(); got != "" {
			t.Errorf("String() = %q, want empty", got)
		}
	})
}
