package mcpclient

import (
	"strings"
	"sync"
)

// tailWriter keeps the last size bytes written to it, so capturing a chatty
// server's stderr costs bounded memory however long the session runs. It is
// safe for concurrent use: os/exec writes to it from its own goroutine.
type tailWriter struct {
	mu        sync.Mutex
	size      int
	buf       []byte
	truncated bool
}

func newTailWriter(size int) *tailWriter {
	return &tailWriter{size: size, buf: make([]byte, 0, size)}
}

// Write never fails. On an error os/exec would stop reading and close the
// pipe, and the server's next write to stderr would fail or kill it with
// SIGPIPE.
func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	n := len(p)
	if len(p) > w.size {
		p = p[len(p)-w.size:]
		w.truncated = true
	}
	if excess := len(w.buf) + len(p) - w.size; excess > 0 {
		w.buf = w.buf[:copy(w.buf, w.buf[excess:])]
		w.truncated = true
	}
	w.buf = append(w.buf, p...)
	return n, nil
}

// String returns the kept output without surrounding whitespace. If earlier
// output was dropped, the result starts with "..." and then the first
// complete line, unless the kept output is a single line.
func (w *tailWriter) String() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	s := strings.TrimSpace(string(w.buf))
	if !w.truncated || s == "" {
		return s
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "...\n" + s
}
