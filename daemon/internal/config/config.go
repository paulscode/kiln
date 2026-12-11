// Package config holds the daemon's process-level configuration: where things live and
// which addresses it listens on. User-facing settings are in package settings.
package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Version is the Kiln release, stamped at build time with -ldflags "-X …config.Version=…".
var Version = "0.0.0-dev"

// TLS server name baked into the build port's certificate. Workstations pass it as
// buildx's `servername=` so the certificate never depends on the server's addresses.
const ServerName = "kiln"

type Config struct {
	DataDir       string // settings, PKI, clients, history (backed up)
	CacheDir      string // BuildKit root (never backed up)
	RunDir        string // sockets and generated config (tmpfs / container rootfs)
	UIAddr        string
	BuildAddr     string
	StoreFile     string // StartOS-side store.json holding the dashboard password
	AddressesFile string // written by the StartOS wrapper
	NodeName      string
	Buildkitd     string
	Runc          string
	RuncShim      string
	CgroupRoot    string
	LogLevel      string
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// FromEnv reads the configuration from the environment (see internal_docs/CONTRACT.md).
func FromEnv() Config {
	data := env("KILN_DATA_DIR", "/data")
	host, _ := os.Hostname()
	return Config{
		DataDir:       data,
		CacheDir:      env("KILN_CACHE_DIR", "/cache"),
		RunDir:        env("KILN_RUN_DIR", "/run/kiln"),
		UIAddr:        env("KILN_UI_ADDR", ":8371"),
		BuildAddr:     env("KILN_BUILD_ADDR", "[::]:8372"),
		StoreFile:     env("KILN_STORE_FILE", filepath.Join(data, "store.json")),
		AddressesFile: env("KILN_ADDRESSES_FILE", filepath.Join(data, "runtime", "addresses.json")),
		NodeName:      env("KILN_NODE_NAME", host),
		Buildkitd:     env("KILN_BUILDKITD", "buildkitd"),
		Runc:          env("KILN_RUNC", "buildkit-runc"),
		RuncShim:      env("KILN_RUNC_SHIM", "/usr/local/bin/kiln-runc"),
		CgroupRoot:    env("KILN_CGROUP_ROOT", "/sys/fs/cgroup"),
		LogLevel:      env("KILN_LOG_LEVEL", "info"),
	}
}

// BuildkitSocket is BuildKit's conventional address, so `buildctl` inside the service
// container works without flags when debugging.
func (c Config) BuildkitSocket() string {
	return env("KILN_BUILDKIT_SOCKET", "/run/buildkit/buildkitd.sock")
}
func (c Config) BuildkitConfig() string { return filepath.Join(c.RunDir, "buildkitd.toml") }
func (c Config) BuildkitRoot() string   { return filepath.Join(c.CacheDir, "buildkit") }
func (c Config) PKIDir() string         { return filepath.Join(c.DataDir, "pki") }
func (c Config) HistoryDir() string     { return filepath.Join(c.DataDir, "history") }
