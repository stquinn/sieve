// Package config manages machine-level Sieve settings that are not specific to
// any one library. It is persisted to the OS config directory (~/.config/sieve/).
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"sieve/logger"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// GlobalConfig stores machine-level settings that are not specific to any one
// library. It is persisted to the OS config directory (~/.config/sieve/).
type GlobalConfig struct {
	LastStorePath   string             `json:"lastStorePath"`
	RecentLibraries []services.Library `json:"recentLibraries,omitempty"`
}

func globalConfigPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(configDir, "sieve")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func LoadGlobalConfig() GlobalConfig {
	path, err := globalConfigPath()
	if err != nil {
		return GlobalConfig{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return GlobalConfig{}
	}
	var config GlobalConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return GlobalConfig{}
	}
	return config
}

func (c GlobalConfig) Save() error {
	path, err := globalConfigPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Recorder implements services.LibraryRecorder backed by GlobalConfig.
// It is stateless — each method reads and writes the config file fresh.
type Recorder struct{}

func (Recorder) Recent() []services.Library {
	return LoadGlobalConfig().RecentLibraries
}

func (Recorder) LastUsed() string {
	return LoadGlobalConfig().LastStorePath
}

func (Recorder) SetLastUsed(id string) {
	c := LoadGlobalConfig()
	c.LastStorePath = id
	_ = c.Save()
}

func (Recorder) AddRecent(lib services.Library) {
	c := LoadGlobalConfig()
	filtered := make([]services.Library, 0, len(c.RecentLibraries))
	for _, e := range c.RecentLibraries {
		if e.Ref != lib.Ref {
			filtered = append(filtered, e)
		}
	}
	c.RecentLibraries = append([]services.Library{lib}, filtered...)
	if len(c.RecentLibraries) > 8 {
		c.RecentLibraries = c.RecentLibraries[:8]
	}
	_ = c.Save()
}

// ValidateStore reports whether the folder at path is a Sieve library: one that
// holds the store's marker (filestore.FileStore.HasMarker), whatever its folders
// are called. It writes nothing. Passed to LibraryService as the validate
// function.
func (Recorder) ValidateStore(path string) error {
	if _, err := os.Stat(filepath.Join(path, "main.go")); err == nil {
		logger.Warn("config: store path looks like source directory", "path", path)
		return fmt.Errorf("looks like the dev directory, not a store")
	}
	fs, err := filestore.NewFileStore(path, "")
	if err != nil {
		return err
	}
	if !fs.HasMarker() {
		return fmt.Errorf("not a store: it has no .sieve marker")
	}
	return nil
}
