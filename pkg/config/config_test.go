package config

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLoadConfig covers each supported format through the steps the CLI runs:
// load, infer defaults, validate.
func TestLoadConfig(t *testing.T) {
	tests := []struct {
		file string
		want map[string]*ServerConfig
	}{
		{
			file: "claude_desktop.json",
			want: map[string]*ServerConfig{
				"filesystem": {
					Name: "filesystem", Type: TransportStdio, Command: "npx",
					Args: []string{"-y", "@anthropic/mcp-server-filesystem", "/tmp"},
					Env:  map[string]string{"DEBUG": "true"},
				},
				"github": {
					Name: "github", Type: TransportStdio, Command: "npx",
					Args: []string{"-y", "@anthropic/mcp-server-github"},
					Env:  map[string]string{"GITHUB_TOKEN": "ghp_xxx"},
				},
			},
		},
		{
			file: "vscode.json", // "servers" key, both transports inferred
			want: map[string]*ServerConfig{
				"postgres": {
					Name: "postgres", Type: TransportStdio, Command: "npx",
					Args: []string{"-y", "@anthropic/mcp-server-postgres"},
					Env:  map[string]string{"DATABASE_URL": "postgres://localhost/mydb"},
				},
				"remote-api": {
					Name: "remote-api", Type: TransportHTTP, URL: "http://localhost:3000/mcp",
					Headers: map[string]string{"Authorization": "Bearer token123"},
				},
			},
		},
		{
			file: "continue.json", // explicit streamable-http type
			want: map[string]*ServerConfig{
				"local-tools": {
					Name: "local-tools", Type: TransportStdio, Command: "npx",
					Args: []string{"-y", "@anthropic/mcp-server-tools"},
				},
				"remote-api": {
					Name: "remote-api", Type: TransportHTTP, URL: "http://localhost:3000/mcp",
					Headers: map[string]string{"Authorization": "Bearer token456"},
				},
			},
		},
		{
			file: "cursor.json", // envFile, auth and tls
			want: map[string]*ServerConfig{
				"prometheus": {
					Name: "prometheus", Type: TransportStdio, Command: "mcp-server-prometheus",
					Args: []string{"--prometheus.url", "http://localhost:9090"},
					Env:  map[string]string{"LOG_LEVEL": "debug"}, EnvFile: ".env",
				},
				"secure-server": {
					Name: "secure-server", Type: TransportHTTP, URL: "https://api.example.com/mcp",
					Headers: map[string]string{"X-API-Key": "secret"},
					Auth:    &OAuthConfig{ClientID: "my-client", ClientSecret: "my-secret", Scopes: []string{"read", "write"}},
					TLS:     &TLSConfig{CACertFile: "/path/to/ca.crt"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			cfg, err := LoadConfig(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			cfg.InferDefaults()
			if err := cfg.Validate(); err != nil {
				t.Errorf("Validate: %v", err)
			}
			for name, got := range cfg.MergedServers() {
				if !reflect.DeepEqual(got, tt.want[name]) {
					t.Errorf("server %q:\ngot  %+v\nwant %+v", name, got, tt.want[name])
				}
			}
			if got := len(cfg.MergedServers()); got != len(tt.want) {
				t.Errorf("got %d servers, want %d", got, len(tt.want))
			}
		})
	}
}

func TestLoadConfig_Errors(t *testing.T) {
	if _, err := LoadConfig("testdata/nonexistent.json"); err == nil {
		t.Error("expected an error for a missing file")
	}
	if _, err := LoadConfig("testdata/test.env"); err == nil {
		t.Error("expected an error for a file that is not JSON")
	}
}

func TestLoadConfig_NullServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(`{"mcpServers": {"a": null}, "servers": {"b": null}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := len(cfg.MergedServers()); got != 2 {
		t.Errorf("got %d servers, want both null entries kept for Validate to report", got)
	}
}

func TestMergedServers_Precedence(t *testing.T) {
	cfg := &Config{
		MCPServers: map[string]*ServerConfig{"test": {Command: "from-mcpServers"}},
		Servers:    map[string]*ServerConfig{"test": {Command: "from-servers"}, "unique": {Command: "only-in-servers"}},
	}

	servers := cfg.MergedServers()
	if len(servers) != 2 || servers["unique"] == nil {
		t.Fatalf("got %v, want the servers from both keys", servers)
	}
	if got := servers["test"].Command; got != "from-mcpServers" {
		t.Errorf("command = %q, want mcpServers to take precedence", got)
	}
}

// TestValidate runs InferDefaults first, as the CLI does, so it also checks
// that inference leaves invalid entries for Validate to report.
func TestValidate(t *testing.T) {
	http := func(url string) *Config {
		return &Config{MCPServers: map[string]*ServerConfig{"test": {Type: TransportHTTP, URL: url}}}
	}
	server := func(srv *ServerConfig) *Config {
		return &Config{MCPServers: map[string]*ServerConfig{"test": srv}}
	}

	tests := []struct {
		name    string
		cfg     *Config
		wantErr string // empty if valid
	}{
		{"http", http("http://localhost:3000/mcp"), ""},
		{"https", http("https://api.example.com/mcp"), ""},
		{"no_servers", &Config{}, "no servers defined"},
		{"null_server", server(nil), "nil configuration"},
		{"stdio_without_command", server(&ServerConfig{Type: TransportStdio}), "requires 'command'"},
		{"no_type_to_infer", server(&ServerConfig{}), "cannot infer transport type"},
		{"unknown_type", server(&ServerConfig{Type: "sse", URL: "http://localhost/sse"}), `unknown transport type "sse"`},
		{"http_without_url", http(""), "requires 'url'"},
		{"url_without_scheme", http("localhost:3000/mcp"), "unsupported scheme"},
		{"url_with_other_scheme", http("ws://localhost:3000/mcp"), "unsupported scheme"},
		{"url_without_host", http("http:///mcp"), "missing host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.InferDefaults()
			err := tt.cfg.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestWarnings(t *testing.T) {
	cfg, err := LoadConfig("testdata/cursor.json")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	warnings := cfg.Warnings()
	got := strings.Join(warnings, "\n")
	if len(warnings) != 2 || strings.Count(got, "secure-server") != 2 || !strings.Contains(got, "OAuth") || !strings.Contains(got, "TLS") {
		t.Errorf("want one OAuth and one TLS warning for secure-server, got:\n%s", got)
	}

	cfg = &Config{MCPServers: map[string]*ServerConfig{"empty": {Auth: &OAuthConfig{}, TLS: &TLSConfig{}}, "null": nil}}
	if got := cfg.Warnings(); len(got) != 0 {
		t.Errorf("want no warnings for empty auth and tls sections, got %q", got)
	}
}

func TestLoadEnvFile(t *testing.T) {
	got, err := loadEnvFile("testdata/test.env")
	if err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	want := map[string]string{
		"API_KEY":      "test-api-key",
		"DATABASE_URL": "postgres://localhost/testdb",
		"SECRET":       "quoted-secret",
		"EMPTY_VALUE":  "",
		"MULTI_WORD":   "hello world",
		"PADDED":       "dGVzdA==",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLoadEnvFile_MalformedLines(t *testing.T) {
	for content, want := range map[string]string{
		"NO_EQUALS_HERE": "missing '='",
		"=value":         "empty key",
	} {
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadEnvFile(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("content %q: err = %v, want one containing %q", content, err, want)
		}
	}
}

func TestMergeServerEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".env", "sub/app.env"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte("FROM_FILE=file-value\nSHARED=from-file"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// "--config mcp.json" gives a configDir of ".".
	t.Chdir(dir)

	const outside = "outside the config directory"
	tests := []struct {
		name, configDir, envFile string
		wantErr                  string // empty if the file is loaded
	}{
		{name: "next_to_config", configDir: filepath.Join(dir, "sub"), envFile: "app.env"},
		{name: "below_config_dir", configDir: dir, envFile: "sub/app.env"},
		{name: "config_in_working_dir", configDir: ".", envFile: ".env"},
		{name: "back_into_config_dir", configDir: ".", envFile: "../" + filepath.Base(dir) + "/.env"},
		{name: "absolute", configDir: "/elsewhere", envFile: filepath.Join(dir, ".env")},
		// These point at files that exist, so only the guard can reject them.
		{name: "above_config_dir", configDir: filepath.Join(dir, "sub"), envFile: "../.env", wantErr: outside},
		{name: "above_relative_config_dir", configDir: "sub", envFile: "../.env", wantErr: outside},
		{name: "missing_file", configDir: dir, envFile: "missing.env", wantErr: "failed to load envFile"},
	}
	want := map[string]string{"FROM_FILE": "file-value", "FROM_MAP": "map-value", "SHARED": "from-map"}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := &ServerConfig{EnvFile: tt.envFile, Env: map[string]string{"FROM_MAP": "map-value", "SHARED": "from-map"}}
			got, err := MergeServerEnv(srv, tt.configDir)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("MergeServerEnv: %v", err)
			}
			if !maps.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
