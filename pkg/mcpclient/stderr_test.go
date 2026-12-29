package mcpclient

import (
	"strings"
	"testing"
)

func TestTailWriter(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"under_limit", []string{"starting\n", "fatal\n"}, "starting\nfatal"},
		{"drops_oldest_and_partial_lines", []string{"line 1\n", "line 2\n", "line 3\n", "line 4\n"}, "...\nline 3\nline 4"},
		{"one_write_over_limit", []string{"early\n", strings.Repeat("x", 40) + "\nfatal: boom\n"}, "...\nfatal: boom"},
		{"single_long_line", []string{strings.Repeat("y", 60) + "\n"}, "...\n" + strings.Repeat("y", 19)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &tailWriter{size: 20}
			for _, s := range tt.writes {
				// A short count or an error would make os/exec close the pipe.
				if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
					t.Fatalf("Write(%d bytes) = %d, %v", len(s), n, err)
				}
			}
			if len(w.buf) > w.size {
				t.Errorf("kept %d bytes, limit %d", len(w.buf), w.size)
			}
			if got := w.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
