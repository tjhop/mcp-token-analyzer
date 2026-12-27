// Package mcpclient provides MCP client implementations for connecting to
// MCP servers via stdio (command execution) and HTTP transports.
package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tjhop/mcp-token-analyzer/internal/version"
	"github.com/tjhop/mcp-token-analyzer/pkg/config"
)

// defaultHTTPTimeout bounds each HTTP request.
const defaultHTTPTimeout = 30 * time.Second

// legacyProtocolVersion is the newest protocol revision that uses the
// initialize handshake, pinned when retrying a stdio server that cannot
// handle the server/discover probe.
const legacyProtocolVersion = "2025-11-25"

// stdioProbeTimeout bounds the first stdio connection attempt, which opens
// with the server/discover probe. It is a variable so tests can shorten it.
var stdioProbeTimeout = 10 * time.Second

// stderrTailSize bounds how much of a stdio server's stderr is kept for each
// connection attempt.
const stderrTailSize = 2 << 10

// stdioWaitDelay bounds how long closing a stdio session waits, once the
// server has exited, for its stderr to reach EOF; processes the server
// started can hold it open indefinitely. It must stay well below the SDK's
// CommandTransport.TerminateDuration, or Close stops waiting first and
// returns an error. It is a variable so tests can shorten it.
var stdioWaitDelay = time.Second

// Connect opens a session with the configured server, which must have passed
// config.Config.Validate. The configDir is used to resolve relative paths in
// the configuration (e.g., envFile).
func Connect(ctx context.Context, srv *config.ServerConfig, configDir string) (*mcp.ClientSession, error) {
	env, err := config.MergeServerEnv(srv, configDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve environment: %w", err)
	}

	switch srv.Type {
	case config.TransportStdio:
		return newStdioSession(ctx, srv, env)
	case config.TransportHTTP:
		return newHTTPSession(ctx, srv)
	default:
		return nil, fmt.Errorf("unsupported transport type: %s", srv.Type)
	}
}

// newMCPClient creates the underlying SDK client. The SDK drops tools it
// considers invalid (e.g. malformed x-mcp-header annotations) from list
// results and reports them only through its logger, so without one the
// analysis would undercount with no explanation.
func newMCPClient(server string) *mcp.Client {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if server != "" {
		logger = logger.With("server", server)
	}

	return mcp.NewClient(&mcp.Implementation{
		Name:    "mcp-token-analyzer",
		Version: version.Version,
	}, &mcp.ClientOptions{
		Logger: logger,
	})
}

// newStdioSession runs srv's command with env added to this process's
// environment, and connects to it over stdio.
func newStdioSession(ctx context.Context, srv *config.ServerConfig, env map[string]string) (*mcp.ClientSession, error) {
	// A server that fails at startup often explains why only on stderr.
	// Each attempt keeps its own tail, so a failure reports the last one's.
	var stderr *tailWriter
	newCmd := func() *exec.Cmd {
		cmd := exec.Command(srv.Command, srv.Args...)
		cmd.Env = os.Environ()
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		stderr = &tailWriter{size: stderrTailSize}
		cmd.Stderr = stderr
		cmd.WaitDelay = stdioWaitDelay
		return cmd
	}

	session, err := connectStdio(ctx, newMCPClient(srv.Name), newCmd)
	if err != nil {
		if tail := stderr.String(); tail != "" {
			err = fmt.Errorf("%w\nserver stderr (last attempt):\n%s", err, tail)
		}
		return nil, fmt.Errorf("failed to connect MCP client and establish session: %w", err)
	}
	return session, nil
}

// connectStdio connects to a stdio server started by newCmd.
//
// The SDK opens with a server/discover probe and falls back to the legacy
// initialize handshake when the probe fails. Some legacy stdio servers exit
// on that unknown method, leaving the fallback a closed pipe, or never answer
// it, so the fallback never runs. So the first attempt is bounded, and if it
// fails after the process started, the command is run again with the legacy
// handshake pinned. A server that was too slow for the probe and then rejects
// that handshake may support only the new protocol, so it gets one last
// attempt without the bound.
//
// Each retry starts a fresh process. The SDK stops the previous process
// before Connect returns its error, but not processes it spawned.
func connectStdio(ctx context.Context, client *mcp.Client, newCmd func() *exec.Cmd) (*mcp.ClientSession, error) {
	first := newCmd()
	probeCtx, cancel := context.WithTimeout(ctx, stdioProbeTimeout)
	session, probeErr := client.Connect(probeCtx, &mcp.CommandTransport{Command: first}, nil)
	cancel()
	// A nil Process means the command never started, so a retry cannot help.
	if probeErr == nil || first.Process == nil || ctx.Err() != nil {
		return session, probeErr
	}

	session, legacyErr := client.Connect(ctx, &mcp.CommandTransport{Command: newCmd()},
		&mcp.ClientSessionOptions{ProtocolVersion: legacyProtocolVersion})
	if legacyErr == nil {
		return session, nil
	}
	err := fmt.Errorf("discover probe: %w; retry with legacy initialize handshake: %w", probeErr, legacyErr)

	// The spec leaves the error code for rejecting initialize to the server,
	// so any JSON-RPC error counts. A server that died returns none.
	var rejection *jsonrpc.Error
	tooSlow := errors.Is(probeErr, context.DeadlineExceeded)
	if !tooSlow || !errors.As(legacyErr, &rejection) || ctx.Err() != nil {
		return nil, err
	}
	session, lastErr := client.Connect(ctx, &mcp.CommandTransport{Command: newCmd()}, nil)
	if lastErr != nil {
		return nil, fmt.Errorf("%w; retry without probe bound: %w", err, lastErr)
	}
	return session, nil
}

// headerRoundTripper wraps an http.RoundTripper to add custom headers to all requests.
type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone the request to avoid mutating the original
	reqCopy := req.Clone(req.Context())
	for k, v := range h.headers {
		// The SDK's own headers carry protocol state, so they win.
		if len(reqCopy.Header.Values(k)) == 0 {
			reqCopy.Header.Set(k, v)
		}
	}
	return h.base.RoundTrip(reqCopy)
}

// newHTTPSession connects to srv over streamable HTTP.
func newHTTPSession(ctx context.Context, srv *config.ServerConfig) (*mcp.ClientSession, error) {
	transport := &mcp.StreamableClientTransport{
		Endpoint: srv.URL,
		HTTPClient: &http.Client{
			Transport: &headerRoundTripper{
				base:    http.DefaultTransport,
				headers: srv.Headers,
			},
			Timeout: defaultHTTPTimeout,
		},
		// The analyzer never consumes server-initiated messages, and the
		// long-lived GET stream would be cut off by the HTTP client timeout
		// on legacy stateful servers.
		DisableStandaloneSSE: true,
	}

	session, err := newMCPClient(srv.Name).Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to MCP server at %s: %w", srv.URL, err)
	}
	return session, nil
}
