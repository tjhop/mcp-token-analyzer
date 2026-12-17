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

// Default timeouts for HTTP connections.
const (
	defaultHTTPTimeout = 30 * time.Second
)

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

// ClientOptions holds optional configuration for creating MCP clients.
type ClientOptions struct {
	Name    string            // Server identifier for multi-server output
	Env     map[string]string // Environment variables for stdio processes
	Headers map[string]string // HTTP headers for HTTP transport
}

// Client wraps an MCP client session and provides a unified interface for MCP operations.
type Client struct {
	*mcp.ClientSession
	Name string // Server identifier for multi-server output
}

// newMCPClient creates the underlying SDK client. The SDK drops tools it
// considers invalid (e.g. malformed x-mcp-header annotations) from list
// results and reports them only through its logger, so without one the
// analysis would undercount with no explanation.
func newMCPClient(opts *ClientOptions) *mcp.Client {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if opts != nil && opts.Name != "" {
		logger = logger.With("server", opts.Name)
	}

	return mcp.NewClient(&mcp.Implementation{
		Name:    "mcp-token-analyzer",
		Version: version.Version,
	}, &mcp.ClientOptions{
		Logger: logger,
	})
}

// NewStdioClient creates an MCP client that connects via stdio by executing the given command.
// The command and args are provided separately. Pass nil for opts if no options are needed.
//
// Servers that cannot handle the server/discover probe are restarted with
// the legacy handshake; see connectStdio.
func NewStdioClient(ctx context.Context, command string, args []string, opts *ClientOptions) (*Client, error) {
	if command == "" {
		return nil, errors.New("MCP command for stdio transport cannot be empty")
	}

	// A server that fails at startup often explains why only on stderr.
	// Each attempt keeps its own tail, so a failure reports the last one's.
	var stderr *tailWriter
	newCmd := func() *exec.Cmd {
		cmd := exec.Command(command, args...)
		if opts != nil && len(opts.Env) > 0 {
			// Start with current environment and add/override with opts.Env
			cmd.Env = os.Environ()
			for k, v := range opts.Env {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
		stderr = newTailWriter(stderrTailSize)
		cmd.Stderr = stderr
		cmd.WaitDelay = stdioWaitDelay
		return cmd
	}

	session, err := connectStdio(ctx, newMCPClient(opts), newCmd)
	if err != nil {
		if tail := stderr.String(); tail != "" {
			err = fmt.Errorf("%w\nserver stderr (last attempt):\n%s", err, tail)
		}
		return nil, fmt.Errorf("failed to connect MCP client and establish session: %w", err)
	}

	client := &Client{ClientSession: session}
	if opts != nil {
		client.Name = opts.Name
	}

	return client, nil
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
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout(ctx))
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

// probeTimeout returns the bound for the first stdio connection attempt. It
// is capped at half of any caller deadline, leaving the rest for stopping the
// first process and retrying.
func probeTimeout(ctx context.Context) time.Duration {
	timeout := stdioProbeTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if half := time.Until(deadline) / 2; half < timeout {
			timeout = half
		}
	}
	return timeout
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

// NewHTTPClient creates an MCP client that connects via HTTP to the given URL.
// Pass nil for opts if no options are needed.
func NewHTTPClient(ctx context.Context, endpoint string, opts *ClientOptions) (*Client, error) {
	var headers map[string]string
	if opts != nil {
		headers = opts.Headers
	}

	httpClient := &http.Client{
		Transport: &headerRoundTripper{
			base:    http.DefaultTransport,
			headers: headers,
		},
		Timeout: defaultHTTPTimeout,
	}

	transport := &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: httpClient,
		// The analyzer never consumes server-initiated messages, and the
		// long-lived GET stream would be cut off by the HTTP client timeout
		// on legacy stateful servers.
		DisableStandaloneSSE: true,
	}

	mcpClient := newMCPClient(opts)
	session, err := mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to MCP server at %s: %w", endpoint, err)
	}

	client := &Client{ClientSession: session}
	if opts != nil {
		client.Name = opts.Name
	}

	return client, nil
}

// NewClientFromConfig creates an MCP client from a server configuration.
// The configDir is used to resolve relative paths in the configuration (e.g., envFile).
func NewClientFromConfig(ctx context.Context, srv *config.ServerConfig, configDir string) (*Client, error) {
	if srv == nil {
		return nil, errors.New("server configuration is nil")
	}

	// Resolve environment variables
	env, err := config.MergeServerEnv(srv, configDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve environment: %w", err)
	}

	opts := &ClientOptions{
		Name:    srv.Name,
		Env:     env,
		Headers: srv.Headers,
	}

	switch srv.Type {
	case config.TransportStdio:
		return NewStdioClient(ctx, srv.Command, srv.Args, opts)
	case config.TransportHTTP:
		return NewHTTPClient(ctx, srv.URL, opts)
	default:
		return nil, fmt.Errorf("unsupported transport type: %s", srv.Type)
	}
}

// Close terminates the MCP client session.
func (c *Client) Close() error {
	err := c.ClientSession.Close()
	// The stdio server exited cleanly, and only a process it started still
	// held the stderr pipe that NewStdioClient opened.
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}
