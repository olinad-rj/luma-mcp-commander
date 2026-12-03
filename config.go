package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Port              int      `json:"port"`
	Host              string   `json:"host"`
	Token             string   `json:"token"`
	Hostname          string   `json:"hostname"`
	AllowedDirs       []string `json:"allowedDirectories"`
	BlockedCommands   []string `json:"blockedCommands"`
}

func defaultBlockedCommands() []string {
	return []string{"format ", "diskpart", "bcdedit", "shutdown", "del /s /q c:\\"}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func defaultConfigPath() string {
	if p := os.Getenv("MCP_CONFIG_PATH"); p != "" {
		return p
	}
	return filepath.Join(exeDir(), "config.json")
}

func loadConfig(cfgPath string) (*Config, error) {
	cfg := &Config{
		Port:            7777,
		Host:            "127.0.0.1",
		Token:           randomHex(24),
		Hostname:        "luma-mcp",
		AllowedDirs:     []string{},
		BlockedCommands: defaultBlockedCommands(),
	}

	data, err := os.ReadFile(cfgPath)
	if err == nil {
		_ = json.Unmarshal(data, cfg)
		if cfg.Port <= 0 {
			cfg.Port = 7777
		}
		if cfg.Host == "" {
			cfg.Host = "127.0.0.1"
		}
		if cfg.Token == "" {
			cfg.Token = randomHex(24)
		}
		if cfg.Hostname == "" {
			cfg.Hostname = "luma-mcp"
		}
		if len(cfg.BlockedCommands) == 0 {
			cfg.BlockedCommands = defaultBlockedCommands()
		}
		return cfg, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if err := saveConfig(cfgPath, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func saveConfig(cfgPath string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := cfgPath + ".tmp-" + randomHex(4)
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, cfgPath)
}

func expandPath(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}

func assertPathAllowed(raw string, cfg *Config) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("caminho vazio")
	}
	p := expandPath(raw)
	if len(cfg.AllowedDirs) == 0 {
		return p, nil
	}
	lowerP := strings.ToLower(filepath.Clean(p))
	for _, d := range cfg.AllowedDirs {
		base := strings.ToLower(filepath.Clean(expandPath(d)))
		if lowerP == base || strings.HasPrefix(lowerP, base+string(filepath.Separator)) {
			return p, nil
		}
	}
	return "", errors.New("caminho fora de allowedDirectories: " + p)
}

func assertCommandAllowed(cmd string, cfg *Config) error {
	low := strings.ToLower(cmd)
	for _, b := range cfg.BlockedCommands {
		if b != "" && strings.Contains(low, strings.ToLower(b)) {
			return errors.New("comando bloqueado pela política: " + b)
		}
	}
	return nil
}
