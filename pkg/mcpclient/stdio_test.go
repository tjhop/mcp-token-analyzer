package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The test binary doubles as a fake stdio MCP server: when fakeServerModeEnv
// is set, TestMain runs the server instead of the tests. Each start appends a
// line to the file named by fakeServerSpawnLogEnv so tests can count spawns.
const (
	fakeServerModeEnv     = "MCPCLIENT_FAKE_STDIO_SERVER"
	fakeServerSpawnLogEnv = "MCPCLIENT_FAKE_STDIO_SPAWN_LOG"

	// Fake server modes. The first three describe how it reacts to the
	// server/discover probe.
	modeModern         = "modern"           // answers it
	modeExitOnDiscover = "exit-on-discover" // exits, like servers that die on unknown methods
	modeIgnoreDiscover = "ignore-discover"  // never replies
	modeExitOnAny      = "exit-on-any"      // exits on the first message of any kind
	modeRejectAny      = "reject-any"       // answers every request with "method not found"
	modeSlowModernOnly = "slow-modern-only" // starts slower than the probe, rejects initialize as an unknown method
	modeSlowExitOnAny  = "slow-exit-on-any" // starts slower than the probe, then acts like modeExitOnAny

	// fakeSlowStart is how long the slow modes wait before serving. Tests
	// using them set a probe timeout well below it.
	fakeSlowStart = time.Second
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeServerModeEnv); mode != "" {
		runFakeStdioServer(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// runFakeStdioServer serves a real SDK server over stdio, with a filter in
// front of it that mimics how some legacy servers react to server/discover.
func runFakeStdioServer(mode string) {
	if f, err := os.OpenFile(os.Getenv(fakeServerSpawnLogEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, mode)
		f.Close()
	}

	if mode == modeSlowModernOnly || mode == modeSlowExitOnAny {
		time.Sleep(fakeSlowStart)
	}

	pr, pw := io.Pipe()
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
		for sc.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(sc.Bytes(), &msg)

			switch {
			case mode == modeExitOnAny, mode == modeSlowExitOnAny,
				mode == modeExitOnDiscover && msg.Method == "server/discover":
				os.Exit(1)
			case mode == modeRejectAny && msg.ID != nil,
				mode == modeSlowModernOnly && msg.Method == "initialize":
				fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}`+"\n", msg.ID)
				continue
			case mode == modeIgnoreDiscover && msg.Method == "server/discover":
				continue
			}

			if _, err := pw.Write(sc.Bytes()); err != nil {
				return
			}
			if _, err := pw.Write([]byte("\n")); err != nil {
				return
			}
		}
		pw.Close()
	}()

	server := mcp.NewServer(&mcp.Implementation{Name: "fake-stdio", Version: "v0.0.1"}, nil)
	_ = server.Run(context.Background(), &mcp.IOTransport{Reader: pr, Writer: os.Stdout})
}

func TestNewStdioClient_LegacyRetry(t *testing.T) {
	tests := []struct {
		mode         string
		probeTimeout time.Duration
		wantVersion  string
		wantSpawns   int
	}{
		{mode: modeModern, wantVersion: "2026-07-28", wantSpawns: 1},
		{mode: modeExitOnDiscover, wantVersion: legacyProtocolVersion, wantSpawns: 2},
		// Only these cases wait out the probe, so only they get a short one.
		{mode: modeIgnoreDiscover, probeTimeout: 500 * time.Millisecond, wantVersion: legacyProtocolVersion, wantSpawns: 2},
		{mode: modeSlowModernOnly, probeTimeout: fakeSlowStart / 5, wantVersion: "2026-07-28", wantSpawns: 3},
	}

	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			if tt.probeTimeout > 0 {
				setProbeTimeout(t, tt.probeTimeout)
			}
			spawnLog, opts := fakeServerOptions(t, tt.mode)

			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			client, err := NewStdioClient(ctx, os.Args[0], []string{"-test.run=^$"}, opts)
			if err != nil {
				t.Fatalf("NewStdioClient: %v", err)
			}
			defer client.Close()

			if got := client.InitializeResult().ProtocolVersion; got != tt.wantVersion {
				t.Errorf("protocol version = %q, want %q", got, tt.wantVersion)
			}
			if got := countSpawns(t, spawnLog); got != tt.wantSpawns {
				t.Errorf("server spawned %d times, want %d", got, tt.wantSpawns)
			}

			// The session must be usable, not just connected.
			if _, err := client.ListTools(ctx, nil); err != nil {
				t.Errorf("ListTools: %v", err)
			}
		})
	}
}

// Only a server that was too slow for the probe and then rejected initialize
// is worth a third start. These each miss one or both of those.
func TestNewStdioClient_LegacyRetryFails(t *testing.T) {
	for _, mode := range []string{modeExitOnAny, modeRejectAny, modeSlowExitOnAny} {
		t.Run(mode, func(t *testing.T) {
			if mode == modeSlowExitOnAny {
				setProbeTimeout(t, fakeSlowStart/5)
			}
			spawnLog, opts := fakeServerOptions(t, mode)

			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			_, err := NewStdioClient(ctx, os.Args[0], []string{"-test.run=^$"}, opts)
			if err == nil {
				t.Fatal("expected error from a server that fails every handshake")
			}
			if !strings.Contains(err.Error(), "retry with legacy initialize handshake") {
				t.Errorf("error does not report the retry: %v", err)
			}
			if got := countSpawns(t, spawnLog); got != 2 {
				t.Errorf("server spawned %d times, want 2", got)
			}
		})
	}
}

func TestNewStdioClient_NoRetryAfterCancel(t *testing.T) {
	spawnLog, opts := fakeServerOptions(t, modeIgnoreDiscover)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(300*time.Millisecond, cancel)

	_, err := NewStdioClient(ctx, os.Args[0], []string{"-test.run=^$"}, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := countSpawns(t, spawnLog); got != 1 {
		t.Errorf("server spawned %d times after the caller cancelled, want 1", got)
	}
}

func TestProbeTimeout(t *testing.T) {
	setProbeTimeout(t, 10*time.Second)

	if got := probeTimeout(context.Background()); got != 10*time.Second {
		t.Errorf("without deadline: got %v, want %v", got, 10*time.Second)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if got := probeTimeout(ctx); got != 10*time.Second {
		t.Errorf("with distant deadline: got %v, want %v", got, 10*time.Second)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if got := probeTimeout(ctx); got > 2*time.Second || got < time.Second {
		t.Errorf("with near deadline: got %v, want about half of 4s", got)
	}
}

func setProbeTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	orig := stdioProbeTimeout
	stdioProbeTimeout = d
	t.Cleanup(func() { stdioProbeTimeout = orig })
}

func fakeServerOptions(t *testing.T, mode string) (spawnLog string, opts *ClientOptions) {
	t.Helper()
	spawnLog = t.TempDir() + "/spawns"
	return spawnLog, &ClientOptions{
		Name: "fake-" + mode,
		Env: map[string]string{
			fakeServerModeEnv:     mode,
			fakeServerSpawnLogEnv: spawnLog,
			// Under -race, each fake server otherwise lingers on exit, and
			// every retry waits for that exit.
			"GORACE": "atexit_sleep_ms=0",
		},
	}
}

func countSpawns(t *testing.T, spawnLog string) int {
	t.Helper()
	data, err := os.ReadFile(spawnLog)
	if err != nil {
		t.Fatalf("reading spawn log: %v", err)
	}
	return strings.Count(string(data), "\n")
}
