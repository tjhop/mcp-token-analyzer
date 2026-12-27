package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/errgroup"

	"github.com/tjhop/mcp-token-analyzer/pkg/analyzer"
	"github.com/tjhop/mcp-token-analyzer/pkg/config"
	"github.com/tjhop/mcp-token-analyzer/pkg/mcpclient"
)

const (
	tableLabelTotal          = "TOTAL"
	maxConcurrentConnections = 10
	unknownServerName        = "<unknown>"
)

var (
	// serverAnalysisTimeout bounds connecting to and listing one server, so
	// a server that never answers cannot stall the whole run. It is a
	// variable so tests can shorten it.
	serverAnalysisTimeout = 2 * time.Minute

	supportedMCPTransports = []string{string(config.TransportStdio), string(config.TransportHTTP), string(config.TransportStreamableHTTP)}

	// Flags for ad-hoc connections to individual MCP servers.
	flagMCPTransport   = kingpin.Flag("mcp.transport", "Transport to use (stdio, http, streamable-http)").Short('t').Default("stdio").Enum(supportedMCPTransports...)
	flagMCPCommand     = kingpin.Flag("mcp.command", "Command to run (for stdio transport)").Short('c').String()
	flagMCPURL         = kingpin.Flag("mcp.url", "URL to connect to (for http transport)").Short('u').String()
	flagTokenizerModel = kingpin.Flag("tokenizer.model", "Tokenizer model or encoding to use (e.g. gpt-4, o200k_base)").Short('m').Default("gpt-4").String()
	// TODO (@tjhop): add `--tokenizer.list` flag to list available tokenizers/models and exit.

	// Flags for working with mcp.json config files.
	// Allows for connecting to multiple MCP servers at once.
	flagConfigFile   = kingpin.Flag("config", "Path to mcp.json config file").Short('f').String()
	flagServer       = kingpin.Flag("server", "Analyze only this named server from config").Short('s').String()
	flagDetail       = kingpin.Flag("detail", "Show detailed per-server tables").Bool()
	flagContextLimit = kingpin.Flag("limit", "Optional context window limit for percentage calculation").Int()
)

// ServerResult holds the analysis results for a single MCP server.
type ServerResult struct {
	Name string
	// Error is set when the counts are missing or incomplete. Stats
	// gathered before a list failed are kept.
	Error               error
	InstructionTokens   int
	TotalToolTokens     analyzer.ToolTokens
	TotalPromptTokens   analyzer.PromptTokens
	TotalResourceTokens analyzer.ResourceTokens

	// Per-component stats for --detail mode
	ToolStats     []analyzer.ToolTokens
	PromptStats   []analyzer.PromptTokens
	ResourceStats []analyzer.ResourceTokens
}

// TotalTokens returns the grand total of all tokens for this server.
func (r *ServerResult) TotalTokens() int {
	return r.InstructionTokens + r.TotalToolTokens.TotalTokens + r.TotalPromptTokens.TotalTokens + r.TotalResourceTokens.TotalTokens
}

// logAnalysisError prints an error message for a failed component analysis.
func logAnalysisError(componentType, name string, err error) {
	fmt.Fprintf(os.Stderr, "Error analyzing %s %s: %v\n", componentType, name, err)
}

// resolveServerName determines the display name for a server, preferring
// the configured name over the server-reported name.
func resolveServerName(configuredName string, serverInfo *mcp.Implementation) string {
	switch {
	case configuredName != "":
		return configuredName
	case serverInfo != nil && serverInfo.Name != "":
		return serverInfo.Name
	default:
		return unknownServerName
	}
}

func main() {
	kingpin.HelpFlag.Short('h')
	kingpin.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "error running mcp-token-analyzer: %v\n", err)
		stop()
		os.Exit(1) //nolint:gocritic
	}
}

func run(ctx context.Context) error {
	counter, err := analyzer.NewTokenCounter(*flagTokenizerModel)
	if err != nil {
		return fmt.Errorf("failed to initialize token counter: %w", err)
	}

	cfg, configDir, err := loadOrBuildConfig()
	if err != nil {
		return err
	}

	// Applied before validation, so that an invalid or unsupported entry for
	// another server doesn't get in the way.
	if *flagServer != "" {
		srv, ok := cfg.MergedServers()[*flagServer]
		if !ok {
			return fmt.Errorf("server %q not found in config", *flagServer)
		}
		cfg = &config.Config{MCPServers: map[string]*config.ServerConfig{*flagServer: srv}}
	}

	// Unified processing pipeline for both ad-hoc and file-based configs
	cfg.InferDefaults()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	for _, warning := range cfg.Warnings() {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", warning)
	}

	return runAnalysis(ctx, cfg, configDir, counter)
}

// loadOrBuildConfig returns a Config from either a file or CLI flags.
// It also returns the config directory for resolving relative paths (empty for ad-hoc mode).
func loadOrBuildConfig() (*config.Config, string, error) {
	if *flagConfigFile != "" {
		cfg, err := config.LoadConfig(*flagConfigFile)
		if err != nil {
			return nil, "", fmt.Errorf("failed to load config: %w", err)
		}
		return cfg, filepath.Dir(*flagConfigFile), nil
	}

	// Build in-memory config from CLI flags
	cfg, err := buildConfigFromFlags()
	if err != nil {
		return nil, "", err
	}
	return cfg, "", nil // Empty configDir - relative paths resolve from CWD
}

// buildConfigFromFlags creates a Config from CLI flags.
// The resulting Config goes through the same InferDefaults/Validate pipeline as file-based configs.
func buildConfigFromFlags() (*config.Config, error) {
	srv := &config.ServerConfig{}

	switch *flagMCPTransport {
	case "stdio":
		parts := strings.Fields(*flagMCPCommand)
		if len(parts) == 0 {
			return nil, errors.New("--mcp.command is required for stdio transport in single-server mode")
		}
		srv.Command, srv.Args = parts[0], parts[1:]
	case "http", "streamable-http":
		if *flagMCPURL == "" {
			return nil, errors.New("--mcp.url is required for http transport in single-server mode")
		}
		srv.URL = *flagMCPURL
	}

	// Return as Config - Name is set from the map key, Type is inferred by InferDefaults()
	return &config.Config{
		MCPServers: map[string]*config.ServerConfig{
			"": srv,
		},
	}, nil
}

// runAnalysis performs server analysis on the given config.
// This is the unified analysis path for both ad-hoc and file-based configs.
func runAnalysis(ctx context.Context, cfg *config.Config, configDir string, counter *analyzer.TokenCounter) error {
	servers := cfg.MergedServers()

	if len(servers) == 0 {
		return errors.New("no servers to analyze")
	}

	results := connectAndAnalyzeAll(ctx, servers, configDir, counter)

	// Single-server results always include detail tables; multi-server
	// results include them only when explicitly requested via --detail.
	if len(results) == 1 || *flagDetail {
		renderDetailTables(results)
	}

	renderSummary(results)

	var failCount int
	for _, r := range results {
		if r.Error != nil {
			failCount++
		}
	}
	if failCount > 0 {
		return fmt.Errorf("%d of %d servers failed analysis", failCount, len(results))
	}

	return nil
}

// analyzeServer connects to a server and analyzes it.
// Name resolution is handled here: the configured name (map key) takes
// precedence over the server-reported name from the init response. When
// running ad-hoc (empty map key), the server-reported name is used as fallback.
func analyzeServer(ctx context.Context, name string, srv *config.ServerConfig, configDir string, counter *analyzer.TokenCounter) *ServerResult {
	ctx, cancel := context.WithTimeout(ctx, serverAnalysisTimeout)
	defer cancel()

	client, err := mcpclient.NewClientFromConfig(ctx, srv, configDir)
	if err != nil {
		return &ServerResult{Name: resolveServerName(name, nil), Error: err}
	}
	defer client.Close()

	// Resolved before listing so that warnings can name the server.
	var serverInfo *mcp.Implementation
	if initResp := client.InitializeResult(); initResp != nil {
		serverInfo = initResp.ServerInfo
	}

	return analyzeClient(ctx, client, resolveServerName(name, serverInfo), counter)
}

// analyzeClient performs the analysis on an already-connected client. The
// server name labels the result and any warnings.
func analyzeClient(ctx context.Context, client *mcpclient.Client, server string, counter *analyzer.TokenCounter) *ServerResult {
	result := &ServerResult{Name: server}

	initResp := client.InitializeResult()
	if initResp == nil {
		result.Error = errors.New("MCP session not initialized")
		return result
	}

	// Instructions
	result.InstructionTokens = counter.CountTokens(initResp.Instructions)

	// Only analyze components the server advertises support for. This
	// avoids noisy "Method not found" warnings from servers that don't
	// implement all capability types.
	caps := initResp.Capabilities
	var toolsErr, promptsErr, resourcesErr error
	if caps != nil && caps.Tools != nil {
		result.ToolStats, result.TotalToolTokens, toolsErr = analyzeTools(ctx, client, server, counter)
	}
	if caps != nil && caps.Prompts != nil {
		result.PromptStats, result.TotalPromptTokens, promptsErr = analyzePrompts(ctx, client, server, counter)
	}
	if caps != nil && caps.Resources != nil {
		result.ResourceStats, result.TotalResourceTokens, resourcesErr = analyzeResources(ctx, client, server, counter)
	}

	// Counts behind a failed list are short, so the server fails as if it
	// never connected. The stats gathered before the failure stay on the
	// result for the detail tables.
	result.Error = errors.Join(toolsErr, promptsErr, resourcesErr)

	return result
}

// errRepeatedCursor marks a list whose pagination would never end.
var errRepeatedCursor = errors.New("server repeated a pagination cursor")

// errMethodNotFound matches a JSON-RPC "method not found" error by code
// anywhere in an error's chain. Over HTTP the SDK wraps the server's error
// together with a transport error of the same type, so errors.As could pick
// the wrong one.
var errMethodNotFound = &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound}

// pageFunc fetches the page of a list method that starts at cursor.
type pageFunc[T any] func(ctx context.Context, cursor string) (items []*T, nextCursor string, err error)

// listAll fetches every page of a list method. It returns the items received
// before an error along with the error, which names the list.
//
// A capability can cover several list methods (resources covers
// resources/templates/list too), and servers often implement only some of
// them. A list the server rejects as "method not found" on the first page is
// therefore empty, with a warning naming the server, rather than a failure.
//
// It stands in for the SDK's paginating iterators (ClientSession.Tools and
// friends), which follow whatever cursor the server returns. Against a server
// that repeats a cursor they keep requesting until the per-server budget runs
// out. On a 2026-07-28 session, a repeated page with a positive ttlMs is
// served from the session's list cache instead, with no request and no ctx
// check, so the loop never ends.
func listAll[T any](ctx context.Context, server, list string, fetch pageFunc[T]) ([]*T, error) {
	var all []*T
	seen := make(map[string]bool)
	cursor := ""
	for {
		items, next, err := fetch(ctx, cursor)
		if err != nil {
			if cursor == "" && errors.Is(err, errMethodNotFound) {
				fmt.Fprintf(os.Stderr, "Warning: %s does not implement listing %s; counted as empty\n", server, list)
				return nil, nil
			}
			return all, fmt.Errorf("listing %s: %w", list, err)
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		if seen[next] {
			return all, fmt.Errorf("listing %s: %w %q", list, errRepeatedCursor, next)
		}
		seen[next] = true
		cursor = next
	}
}

// withoutNulls drops null entries from a list and warns about them. A null
// entry has nothing to count, so the server's totals are still complete.
func withoutNulls[T any](server, list string, items []*T) []*T {
	kept := slices.DeleteFunc(items, func(item *T) bool { return item == nil })
	if skipped := len(items) - len(kept); skipped > 0 {
		fmt.Fprintf(os.Stderr, "Warning: %s returned %d null %s; skipped\n", server, skipped, list)
	}
	return kept
}

// analyzeTools lists and analyzes all tools from the server.
// Returns the per-tool stats, the accumulated totals, and any listing error;
// stats for the tools listed before the error are kept.
// Callers should check server capabilities before calling this function.
//
// Note: some variations of mcp.json format have the concept of allowed/denied
// tools. If/when that is standardized, this project may support it. For now,
// we always attempt to load and analyze all tools.
func analyzeTools(ctx context.Context, client *mcpclient.Client, server string, counter *analyzer.TokenCounter) ([]analyzer.ToolTokens, analyzer.ToolTokens, error) {
	total := analyzer.ToolTokens{Name: tableLabelTotal}

	tools, listErr := listAll(ctx, server, "tools", func(ctx context.Context, cursor string) ([]*mcp.Tool, string, error) {
		res, err := client.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, "", err
		}
		return res.Tools, res.NextCursor, nil
	})
	tools = withoutNulls(server, "tools", tools)

	var stats []analyzer.ToolTokens
	for _, tool := range tools {
		toolStats, err := counter.AnalyzeTool(tool)
		if err != nil {
			logAnalysisError("tool", tool.Name, err)
			continue
		}
		stats = append(stats, toolStats)
		total.Add(toolStats)
	}

	return stats, total, listErr
}

// analyzePrompts lists and analyzes all prompts from the server.
// Like analyzeTools, it keeps the stats gathered before a listing error.
// Callers should check server capabilities before calling this function.
func analyzePrompts(ctx context.Context, client *mcpclient.Client, server string, counter *analyzer.TokenCounter) ([]analyzer.PromptTokens, analyzer.PromptTokens, error) {
	total := analyzer.PromptTokens{Name: tableLabelTotal}

	prompts, listErr := listAll(ctx, server, "prompts", func(ctx context.Context, cursor string) ([]*mcp.Prompt, string, error) {
		res, err := client.ListPrompts(ctx, &mcp.ListPromptsParams{Cursor: cursor})
		if err != nil {
			return nil, "", err
		}
		return res.Prompts, res.NextCursor, nil
	})
	prompts = withoutNulls(server, "prompts", prompts)

	var stats []analyzer.PromptTokens
	for _, prompt := range prompts {
		promptStats, err := counter.AnalyzePrompt(prompt)
		if err != nil {
			logAnalysisError("prompt", prompt.Name, err)
			continue
		}
		stats = append(stats, promptStats)
		total.Add(promptStats)
	}

	return stats, total, listErr
}

// analyzeResources lists and analyzes all resources and resource templates from the server.
// Like analyzeTools, it keeps the stats gathered before a listing error, and
// a failed resources list does not stop the templates list.
// Callers should check server capabilities before calling this function.
func analyzeResources(ctx context.Context, client *mcpclient.Client, server string, counter *analyzer.TokenCounter) ([]analyzer.ResourceTokens, analyzer.ResourceTokens, error) {
	total := analyzer.ResourceTokens{Name: tableLabelTotal}

	resources, resourcesErr := listAll(ctx, server, "resources", func(ctx context.Context, cursor string) ([]*mcp.Resource, string, error) {
		res, err := client.ListResources(ctx, &mcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return nil, "", err
		}
		return res.Resources, res.NextCursor, nil
	})
	templates, templatesErr := listAll(ctx, server, "resource templates", func(ctx context.Context, cursor string) ([]*mcp.ResourceTemplate, string, error) {
		res, err := client.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{Cursor: cursor})
		if err != nil {
			return nil, "", err
		}
		return res.ResourceTemplates, res.NextCursor, nil
	})
	resources = withoutNulls(server, "resources", resources)
	templates = withoutNulls(server, "resource templates", templates)

	var stats []analyzer.ResourceTokens
	for _, resource := range resources {
		resourceStats, err := counter.AnalyzeResource(resource)
		if err != nil {
			logAnalysisError("resource", resource.Name, err)
			continue
		}
		stats = append(stats, resourceStats)
		total.Add(resourceStats)
	}

	for _, template := range templates {
		templateStats, err := counter.AnalyzeResourceTemplate(template)
		if err != nil {
			logAnalysisError("resource template", template.Name, err)
			continue
		}
		stats = append(stats, templateStats)
		total.Add(templateStats)
	}

	return stats, total, errors.Join(resourcesErr, templatesErr)
}

// connectAndAnalyzeAll connects to all servers in parallel and returns results.
// The servers map and its ServerConfig values are treated as read-only; concurrent
// goroutines only read configuration data, never modify it.
func connectAndAnalyzeAll(ctx context.Context, servers map[string]*config.ServerConfig, configDir string, counter *analyzer.TokenCounter) []*ServerResult {
	var (
		results []*ServerResult
		mu      sync.Mutex
	)

	// Using errgroup.Group over sync.WaitGroup for built in concurrency
	// limiter.
	var g errgroup.Group
	g.SetLimit(maxConcurrentConnections)

	for name, srv := range servers {
		g.Go(func() error {
			result := analyzeServer(ctx, name, srv, configDir, counter)
			mu.Lock()
			defer mu.Unlock()
			results = append(results, result)
			// Don't return error - we want to continue analyzing other servers
			return nil
		})
	}

	// Errors are captured in individual results, not returned via errgroup.
	// Each goroutine returns nil to allow all servers to be processed.
	_ = g.Wait()

	// Sort results by name for consistent output
	sort.Slice(results, func(i, j int) bool {
		return results[i].Name < results[j].Name
	})

	return results
}
