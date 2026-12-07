package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// SavedConfig stores CLI connection settings and credentials on disk.
type SavedConfig struct {
	Server         string `json:"server,omitempty"`
	KeyID          string `json:"key_id,omitempty"`
	PrivateKeyFile string `json:"private_key_file,omitempty"`
	Token          string `json:"token,omitempty"`
	Cookie         string `json:"cookie,omitempty"`
	UserName       string `json:"user_name,omitempty"`
	CACert         string `json:"ca_cert,omitempty"`
	Insecure       bool   `json:"insecure,omitempty"`
}

func defaultConfigPath() string {
	if p := os.Getenv("ANYWHERE_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "anywhere", "config.json")
}

func loadSavedConfig(path string) (*SavedConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &SavedConfig{}, nil
		}
		return nil, err
	}
	var cfg SavedConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func saveConfig(path string, cfg *SavedConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func envBool(key string) (val bool, set bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true, true
	case "0", "false", "no":
		return false, true
	default:
		return false, false
	}
}
