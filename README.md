# MCP Token Analyzer

[![license](https://img.shields.io/github/license/tjhop/mcp-token-analyzer)](https://github.com/tjhop/mcp-token-analyzer/blob/master/LICENSE)
[![Go Report Card](https://goreportcard.com/badge/github.com/tjhop/mcp-token-analyzer)](https://goreportcard.com/report/github.com/tjhop/mcp-token-analyzer)
[![golangci-lint](https://github.com/tjhop/mcp-token-analyzer/actions/workflows/golangci-lint.yaml/badge.svg)](https://github.com/tjhop/mcp-token-analyzer/actions/workflows/golangci-lint.yaml)
[![Latest Release](https://img.shields.io/github/v/release/tjhop/mcp-token-analyzer)](https://github.com/tjhop/mcp-token-analyzer/releases/latest)
[![GitHub Downloads (all assets, all releases)](https://img.shields.io/github/downloads/tjhop/mcp-token-analyzer/total)](https://github.com/tjhop/mcp-token-analyzer/releases/latest)

## About
`mcp-token-analyzer` is a CLI tool designed to connect to a Model Context Protocol (MCP) server, retrieve its tool definitions and schema, and analyze the token usage of each tool.
This tool assists developers in optimizing their tool descriptions and schemas for efficient context usage with LLMs.
It provides similar data to the `/context` slash command in claude code, except it's claude agnostic and specific to analyzing MCP servers.

Example analyzing [prometheus-mcp](https://github.com/prometheus/prometheus-mcp):

```bash
~/go/src/github.com/tjhop/mcp-token-analyzer (main [ ]) -> ./mcp-token-analyzer --mcp.transport http --mcp.url "http://localhost:8080/mcp"
Tool Analysis (sorted by total tokens)
┌────────────────┬───────────────────┬──────┬──────┬────────┬────────┬────────┬───────┐
│     Server     │       Tool        │ Name │ Desc │ Schema │ Output │ Annot. │ Total │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ range_query       │ 2    │ 8    │ 213    │ 0      │ 18     │ 241   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ label_values      │ 2    │ 16   │ 203    │ 0      │ 18     │ 239   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ delete_series     │ 2    │ 49   │ 154    │ 0      │ 24     │ 229   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ label_names       │ 2    │ 18   │ 182    │ 0      │ 18     │ 220   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ exemplar_query    │ 4    │ 18   │ 176    │ 0      │ 20     │ 218   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ series            │ 1    │ 6    │ 190    │ 0      │ 18     │ 215   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ query             │ 1    │ 8    │ 119    │ 0      │ 18     │ 146   │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ targets_metadata  │ 2    │ 10   │ 68     │ 0      │ 18     │ 98    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ snapshot          │ 1    │ 29   │ 30     │ 0      │ 24     │ 84    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ docs_search       │ 2    │ 14   │ 49     │ 0      │ 18     │ 83    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ metric_metadata   │ 2    │ 11   │ 48     │ 0      │ 18     │ 79    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ docs_read         │ 2    │ 15   │ 34     │ 0      │ 18     │ 69    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ reload            │ 1    │ 19   │ 14     │ 0      │ 24     │ 58    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ clean_tombstones  │ 4    │ 14   │ 14     │ 0      │ 25     │ 57    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ ready             │ 1    │ 23   │ 14     │ 0      │ 19     │ 57    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ quit              │ 1    │ 15   │ 14     │ 0      │ 23     │ 53    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ tsdb_stats        │ 3    │ 10   │ 14     │ 0      │ 19     │ 46    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ healthy           │ 1    │ 12   │ 14     │ 0      │ 18     │ 45    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ list_rules        │ 2    │ 10   │ 14     │ 0      │ 18     │ 44    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ alertmanagers     │ 3    │ 7    │ 14     │ 0      │ 19     │ 43    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ wal_replay_status │ 4    │ 5    │ 14     │ 0      │ 20     │ 43    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ docs_list         │ 2    │ 7    │ 14     │ 0      │ 18     │ 41    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ list_targets      │ 2    │ 6    │ 14     │ 0      │ 18     │ 40    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ list_alerts       │ 3    │ 4    │ 14     │ 0      │ 18     │ 39    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ runtime_info      │ 2    │ 4    │ 14     │ 0      │ 18     │ 38    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ build_info        │ 2    │ 4    │ 14     │ 0      │ 18     │ 38    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ flags             │ 1    │ 3    │ 14     │ 0      │ 18     │ 36    │
├────────────────┼───────────────────┼──────┼──────┼────────┼────────┼────────┼───────┤
│ prometheus-mcp │ config            │ 1    │ 3    │ 14     │ 0      │ 17     │ 35    │
└────────────────┴───────────────────┴──────┴──────┴────────┴────────┴────────┴───────┘

Resource Analysis (sorted by total tokens)
┌────────────────┬─────────────────────────────────────────────────┬──────┬─────┬──────┬───────┐
│     Server     │                    Resource                     │ Name │ URI │ Desc │ Total │
├────────────────┼─────────────────────────────────────────────────┼──────┼─────┼──────┼───────┤
│ prometheus-mcp │ Official Prometheus Documentation               │ 3    │ 8   │ 15   │ 26    │
├────────────────┼─────────────────────────────────────────────────┼──────┼─────┼──────┼───────┤
│ prometheus-mcp │ List of Official Prometheus Documentation Files │ 6    │ 4   │ 15   │ 25    │
└────────────────┴─────────────────────────────────────────────────┴──────┴─────┴──────┴───────┘

Token Analysis Summary
┌────────────────┬──────────────┬───────┬─────────┬───────────┬──────────────┐
│   MCP Server   │ Instructions │ Tools │ Prompts │ Resources │ Total Tokens │
├────────────────┼──────────────┼───────┼─────────┼───────────┼──────────────┤
│ prometheus-mcp │ 3,801        │ 2,634 │ 0       │ 51        │ 6,486        │
├────────────────┼──────────────┼───────┼─────────┼───────────┼──────────────┤
│     TOTAL      │    3,801     │ 2,634 │    0    │    51     │    6,486     │
└────────────────┴──────────────┴───────┴─────────┴───────────┴──────────────┘
```

## Features
- Transport Support
  - `stdio`: Execute a local binary
  - `http`: Connect to a streamable HTTP endpoint, stateful or stateless
    - Redirects are only followed within the same origin (plus `http` to `https` on the same host's default ports), so point `--mcp.url` or the config `url` at the final endpoint
    - Configured `headers` never replace one the MCP transport sets, such as `Content-Type`
  - `streamable-http`: Alias for `http`, used by some MCP clients (Continue, Roo Code, Anthropic MCP Registry)
  - Protocol version is negotiated automatically: `2026-07-28` via `server/discover`, falling back to the legacy `initialize` handshake (`2025-11-25`) when a server rejects it
  - `stdio` servers that exit on the `server/discover` probe, or don't answer it within 10 seconds, are restarted with the legacy handshake
  - A `stdio` server's stderr is not shown, except that when it fails to connect, the error ends with the last lines it wrote there on its last attempt
- Configuration File Support
  - Load server configurations from `mcp.json` files
  - Compatible with Claude Desktop, Cursor, VS Code, and Continue formats
  - Analyze multiple MCP servers in parallel; each gets 2 minutes to connect and list its components, so one unresponsive server can't stall the run
  - Filter to a single server with `--server`
- Comprehensive MCP Analysis
  - Server Instructions: Token count for server-level instruction text
  - Tools: Token breakdown for names, descriptions, input/output schemas, and annotations
    - Annotations are counted as the MCP Go SDK serializes them, which always includes `readOnlyHint` and `idempotentHint`, even when a server omits them
  - Prompts: Token breakdown for names, descriptions, and arguments
  - Resources & Templates: Token breakdown for names, URIs, and descriptions
- Token Counting
  - Uses `tiktoken` via [tiktoken-go](https://github.com/pkoukk/tiktoken-go) (defaults to `cl100k_base` / GPT-4)
  - Configurable tokenizer model via `--tokenizer.model`
  - See [Supported Tokenizer Models](#supported-tokenizer-models) for available models and encodings
- Reporting
  - Summary table showing token usage per server
  - Detail tables showing per-component token breakdowns (always shown for single-server, opt-in via `--detail` for multi-server)
  - Context window percentage calculation via `--limit`
  - A server that fails to connect, or whose tool, prompt or resource list fails part-way, shows as `ERROR` in the summary with the reason, is left out of the totals, and makes the run exit non-zero; detail tables still show what was counted before a list failed
    - A list whose server returns a pagination cursor it already returned fails right away, rather than paging forever
    - A list the server doesn't implement ("method not found"), such as resource templates on a server with only plain resources, counts as empty with a warning on stderr instead
  - `null` entries in a server's tool, prompt or resource lists are skipped with a warning on stderr; they have nothing to count, so the server's totals are still complete

## Installation and Usage

### Go

With a working go environment, the tool can be installed like so:

```bash
go install github.com/tjhop/mcp-token-analyzer@latest
/path/to/mcp-token-analyzer <flags>
```

### System Packages
Download a release appropriate for your system from the [Releases](https://github.com/tjhop/mcp-token-analyzer/releases) page.

```shell
# install system package (example assuming Debian based)
apt install /path/to/package
```

_Note_: While packages are built for several systems, there are currently no plans to attempt to submit packages to upstream package repositories.

### Building from Source

```bash
make build
./mcp-token-analyzer --help
```

## Security and Authentication

OAuth 2.0 and custom TLS configuration fields are parsed from config files but not yet implemented. When present, a warning is emitted. See the [ROADMAP](ROADMAP.md) for planned authentication support.

## Development
### Development Environment with Devbox + Direnv
If you use [Devbox](https://www.jetify.com/devbox) and
[Direnv](https://direnv.net/), then simply entering the directory for the repo
should set up the needed software.

### Building

The included Makefile has several targets to aid in development:

```bash
~/go/src/github.com/tjhop/mcp-token-analyzer (main [ ]) -> make

Usage:
  make <target>

Targets:
  help                           print this help message
  tidy                           tidy modules
  fmt                            apply go code style formatter
  lint                           run linters
  binary                         build a binary
  build                          alias for `binary`
  build-all                      test release process with goreleaser, does not publish/upload
  test                           run tests
```

## Configuration Files

The tool can load MCP server configurations from JSON files, supporting formats used by Claude Desktop, Cursor, VS Code, and Continue.

### Supported Formats

**Claude Desktop / Cursor format** (`mcpServers` key):
```json
{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@anthropic/mcp-server-filesystem", "/tmp"],
      "env": { "DEBUG": "true" }
    },
    "remote-api": {
      "url": "http://localhost:3000/mcp",
      "headers": { "Authorization": "Bearer token123" }
    }
  }
}
```

**VS Code format** (`servers` key):
```json
{
  "servers": {
    "postgres": {
      "command": "npx",
      "args": ["-y", "@anthropic/mcp-server-postgres"]
    }
  }
}
```

**Continue format** (`mcpServers` with explicit `streamable-http` type):
```json
{
  "mcpServers": {
    "remote-api": {
      "type": "streamable-http",
      "url": "http://localhost:3000/mcp"
    }
  }
}
```

Both `mcpServers` and `servers` keys can be present in the same file; `mcpServers` takes precedence for duplicate server names.

### Server Configuration Options

| Field | Description |
|-------|-------------|
| `type` | Transport type (optional, inferred from `command` or `url` if omitted) |
| `command` | Command to execute (stdio transport) |
| `args` | Command arguments (stdio transport) |
| `url` | Server URL (http transport, must be http:// or https://) |
| `env` | Environment variables for the process |
| `envFile` | Path to .env file (relative to config file location) |
| `headers` | HTTP headers for requests (http transport) |

The transport type (`stdio` or `http`) is automatically inferred from the presence of `command` or `url` fields. The `streamable-http` type is accepted and normalized to `http`.

### Multi-Server Output

When analyzing multiple servers, the tool displays a summary table showing token usage across all servers. Use `--detail` to additionally display per-component detail tables (tools, prompts, resources) with entries from all servers sorted by total tokens. Each row includes the server name so components can be traced back to their origin.

When analyzing a single server (either ad-hoc via CLI flags or via `--server`), detail tables are always shown automatically.

## Supported Tokenizer Models

The `--tokenizer.model` flag accepts any model name recognized by [tiktoken-go](https://github.com/pkoukk/tiktoken-go). The model name determines which encoding (tokenization scheme) is used for counting. The default is `gpt-4` (`cl100k_base`).

### Encodings and Models

| Encoding | Models |
|----------|--------|
| `o200k_base` | `gpt-4.5`, `gpt-4.1`, `gpt-4o` (and dated variants like `gpt-4o-2024-05-13`) |
| `cl100k_base` | `gpt-4`, `gpt-3.5-turbo` (and dated variants), `text-embedding-ada-002`, `text-embedding-3-small`, `text-embedding-3-large` |
| `p50k_base` | `text-davinci-003`, `text-davinci-002`, `code-davinci-002`, `code-cushman-002` |
| `r50k_base` | `text-davinci-001`, `text-curie-001`, `text-babbage-001`, `text-ada-001`, `davinci`, `curie`, `babbage`, `ada` |

You can also pass an encoding name directly (e.g., `--tokenizer.model o200k_base`) if you prefer to specify the encoding rather than a model name.

### Limitations

- **Anthropic Claude models are not supported** by tiktoken-go. There is no official tokenizer for Claude models. When analyzing MCP servers used with Claude, the token counts are approximate. Using `o200k_base` or `cl100k_base` provides a reasonable estimate but will not match Claude's actual tokenization.
- tiktoken-go's model list reflects OpenAI's public models. Newer or experimental models may not be recognized until the library is updated.

## Command Line Flags

```
usage: mcp-token-analyzer [<flags>]

Flags:
  -h, --[no-]help                Show context-sensitive help (also try
                                 --help-long and --help-man).
  -t, --mcp.transport=stdio      Transport to use (stdio, http, streamable-http)
  -c, --mcp.command=MCP.COMMAND  Command to run (for stdio transport)
  -u, --mcp.url=MCP.URL          URL to connect to (for http transport)
  -m, --tokenizer.model="gpt-4"  Tokenizer model or encoding to use (e.g. gpt-4,
                                 o200k_base)
  -f, --config=CONFIG            Path to mcp.json config file
  -s, --server=SERVER            Analyze only this named server from config
      --[no-]detail              Show detailed per-server tables
      --limit=LIMIT              Context window limit for percentage calculation
```
