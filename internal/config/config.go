package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultConfigName sets the default config file name.
const DefaultConfigName = "rcon.yaml"

// DefaultConfigEnv is the name of the environment, which is taken
// as default unless another value is passed.
const DefaultConfigEnv = "default"

var (
	// ErrConfigValidation is when config validation completed with errors.
	ErrConfigValidation = errors.New("config validation error")

	// ErrUnsupportedFileExt is returned when config file has an unsupported
	// extension. Allowed extensions is `.json`, `.yml`, `.yaml`.
	ErrUnsupportedFileExt = errors.New("unsupported file extension")
)

// Config allows to take a remote server address and password from
// the configuration file. This enables not to specify these flags when
// running the CLI.
//
// Example:
// ```yaml
// default:
//
//	address: "127.0.0.1:16260"
//	password: "password"
//
// ```.
type Config map[string]Session

// ExpandPath expands leading ~ and environment variables ($HOME, etc.) in a path.
func ExpandPath(p string) string {
	if p == "" {
		return ""
	}

	p = os.ExpandEnv(p)

	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}

			return filepath.Join(home, p[2:])
		}
	}

	return p
}

// NewConfig finds and parses config file with remote server credentials.
func NewConfig(name string) (*Config, error) {
	cfg := new(Config)
	if err := cfg.ParseFromFile(name); err != nil {
		return nil, fmt.Errorf("parse file: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}

	return cfg, nil
}

// ParseFromFile reads a configuration file from disk and loads its contents into
// the application's config structure. YAML and JSON files are supported.
// When name is empty, default locations are searched in order and a missing file
// is not treated as an error.
func (cfg *Config) ParseFromFile(name string) error {
	if name != "" {
		return cfg.parse(ExpandPath(name))
	}

	for _, candidate := range defaultConfigPaths() {
		err := cfg.parse(candidate)
		if err == nil {
			return nil
		}

		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	*cfg = Config{DefaultConfigEnv: {}}

	return nil
}

func defaultConfigPaths() []string {
	var paths []string

	// 1. Current working directory.
	paths = append(paths, DefaultConfigName)

	// 2. User config / home directories.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths,
			filepath.Join(home, ".config", "rcon", DefaultConfigName),
			filepath.Join(home, DefaultConfigName),
		)
	}

	// 3. Directory containing the executable.
	if exe, err := os.Executable(); err == nil && exe != "" {
		paths = append(paths, filepath.Join(filepath.Dir(exe), DefaultConfigName))
	} else if binDir, err := filepath.Abs(filepath.Dir(os.Args[0])); err == nil {
		paths = append(paths, filepath.Join(binDir, DefaultConfigName))
	}

	// 4. System-wide config on Unix systems.
	if runtime.GOOS != "windows" {
		paths = append(paths, filepath.Join("/etc", DefaultConfigName))
	}

	return paths
}

// ResolveConfigPath returns the resolved path to the config file that will be
// loaded (either the explicitly provided name or the first existing default
// location). Returns empty string if no default config file exists.
func ResolveConfigPath(name string) string {
	if name != "" {
		return ExpandPath(name)
	}

	for _, candidate := range defaultConfigPaths() {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}

	return ""
}

// CheckFilePermissions returns a warning message on Unix systems if the config
// file is world-readable (other-read bit set). Returns empty string if safe or
// on Windows.
func CheckFilePermissions(name string) string {
	if runtime.GOOS == "windows" || name == "" {
		return ""
	}

	info, err := os.Stat(ExpandPath(name))
	if err != nil {
		return ""
	}

	if info.Mode().Perm()&0o004 != 0 {
		return fmt.Sprintf("warning: config file %q is world-readable (mode %04o); consider running 'chmod 600 %s'",
			name, info.Mode().Perm(), name)
	}

	return ""
}

// Validate validates the config fields.
func (cfg *Config) Validate() error {
	if cfg == nil {
		return fmt.Errorf("%w: config is not set", ErrConfigValidation)
	}

	for key, ses := range *cfg {
		switch ses.Type {
		case "", ProtocolRCON, ProtocolTELNET, ProtocolWebRCON:
		default:
			return fmt.Errorf("%w: unsupported type in %s environment", ErrConfigValidation, key)
		}
	}

	return nil
}

func (cfg *Config) parse(name string) error {
	file, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read file: %w", err)
	}

	switch ext := strings.ToLower(filepath.Ext(name)); ext {
	case ".yml", ".yaml":
		err = yaml.Unmarshal(file, cfg)
	case ".json":
		err = json.Unmarshal(file, cfg)
	default:
		err = fmt.Errorf("%w %s", ErrUnsupportedFileExt, ext)
	}

	return err
}
