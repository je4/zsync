package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config holds the runtime configuration for the Zotero MCP server (HTTP(S) or stdio).
type Config struct {
	Service                    string `toml:"service"`
	Transport                  string `toml:"transport"`
	Listen                     string `toml:"listen"`
	Path                       string `toml:"path"`
	TLS                        bool   `toml:"tls"`
	CertChain                  string `toml:"certchain"`
	PrivateKey                 string `toml:"privatekey"`
	Endpoint                   string `toml:"endpoint"`
	Apikey                     string `toml:"apikey"`
	DefaultGroupID             int64  `toml:"default_group_id"`
	ReadOnly                   bool   `toml:"read_only"`
	Stateless                  bool   `toml:"stateless"`
	JSONResponse               bool   `toml:"json_response"`
	DisableLocalhostProtection bool   `toml:"disable_localhost_protection"`
	AuthToken                  string `toml:"auth_token"`
	Logfile                    string `toml:"logfile"`
	Loglevel                   string `toml:"loglevel"`
	AccessLog                  string `toml:"accesslog"`
}

func defaultConfig() Config {
	return Config{
		Service:   "zotero-mcp",
		Transport: "http",
		Listen:    "127.0.0.1:8080",
		Path:      "/mcp",
		Endpoint:  "https://api.zotero.org",
		ReadOnly:  true,
		Loglevel:  "info",
	}
}

func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".zoteromcp", "zoteromcp.toml")
}

// resolveConfig loads explicitPath if provided, otherwise tries defaultPath and
// falls back to defaultConfig() when defaultPath does not exist.
func resolveConfig(explicitPath, defaultPath string) (Config, string, error) {
	if explicitPath != "" {
		cfg, err := LoadConfig(explicitPath)
		return cfg, explicitPath, err
	}
	if defaultPath != "" {
		if _, err := os.Stat(defaultPath); err == nil {
			cfg, err := LoadConfig(defaultPath)
			return cfg, defaultPath, err
		} else if !errors.Is(err, os.ErrNotExist) {
			return defaultConfig(), "", fmt.Errorf("cannot access default config %s: %w", defaultPath, err)
		}
	}
	return defaultConfig(), "", nil
}

func LoadConfig(filepath string) (Config, error) {
	conf := defaultConfig()
	if _, err := toml.DecodeFile(filepath, &conf); err != nil {
		return conf, fmt.Errorf("cannot load config %s: %w", filepath, err)
	}
	conf.normalize()
	return conf, nil
}

func (c *Config) normalize() {
	if c.Service == "" {
		c.Service = "zotero-mcp"
	}
	c.Transport = strings.ToLower(strings.TrimSpace(c.Transport))
	if c.Transport == "" {
		c.Transport = "http"
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8080"
	}
	if c.Path == "" {
		c.Path = "/mcp"
	}
	if !strings.HasPrefix(c.Path, "/") {
		c.Path = "/" + c.Path
	}
	if c.Endpoint == "" {
		c.Endpoint = "https://api.zotero.org"
	}
	if c.Loglevel == "" {
		c.Loglevel = "info"
	}
}

func (c *Config) Validate() error {
	c.normalize()
	if c.Endpoint == "" {
		return fmt.Errorf("endpoint must not be empty")
	}
	switch c.Transport {
	case "http":
		if c.Listen == "" {
			return fmt.Errorf("listen address must not be empty")
		}
		if c.TLS {
			if c.CertChain == "" || c.PrivateKey == "" {
				return fmt.Errorf("certchain and privatekey are required when tls is enabled")
			}
		}
	case "stdio":
		// HTTP/TLS settings are ignored in stdio mode.
	default:
		return fmt.Errorf("unsupported transport %q (expected \"http\" or \"stdio\")", c.Transport)
	}
	return nil
}

func dotEnvCandidates(cfgFile string) []string {
	candidates := []string{".env"}
	if cfgFile != "" {
		cfgDir := filepath.Dir(cfgFile)
		candidates = append(candidates,
			filepath.Join(cfgDir, ".env"),
			filepath.Join(cfgDir, "..", ".env"),
		)
	}
	return candidates
}

// readDotEnvValue reads a single key from the first matching .env file without modifying process env.
func readDotEnvValue(key string, paths ...string) string {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		val, found := scanDotEnvKey(f, key)
		_ = f.Close()
		if found {
			return val
		}
	}
	return ""
}

func scanDotEnvKey(f *os.File, key string) (string, bool) {
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		return v, true
	}
	return "", false
}

func isDetectAPIKey(key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), "detect")
}
