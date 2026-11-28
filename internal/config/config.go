// Package config owns the .reprogate/config.yaml contract: the maintainer
// commits it once per repository and every run of the gate reads it. A tag in
// place of a digest silently defeats the guarantee that two verdicts were
// produced by the same image, so the loader rejects it instead of guessing.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// Schema is the only config schema version v0.1 understands.
	Schema = "reprogate.config/v1"

	// DefaultPath is where the config lives, relative to the repository root.
	DefaultPath = ".reprogate/config.yaml"
)

var (
	// ErrSchema reports a config written against a different schema version.
	ErrSchema = errors.New("unsupported config schema")
	// ErrImageUnpinned reports an image reference without a sha256 digest.
	ErrImageUnpinned = errors.New("image must be digest-pinned")
	// ErrInvalid reports any other structural problem in the config.
	ErrInvalid = errors.New("invalid config")
)

// digestRe matches the digest half of a pinned image reference.
var digestRe = regexp.MustCompile(`^sha256:[0-9a-fA-F]{64}$`)

// Config is the repository-level contract. Setup runs before the reproducer for
// every role (both the commit under test and its control), in the sandbox and
// on a read-only root, so each command must work without network access.
type Config struct {
	Schema string            `yaml:"schema"`
	Image  string            `yaml:"image"`
	Setup  []string          `yaml:"setup,omitempty"`
	Env    map[string]string `yaml:"env,omitempty"`
	Caps   Caps              `yaml:"caps"`
}

// Caps are the resource limits handed to the container engine.
type Caps struct {
	CPUs     float64 `yaml:"cpus"`
	MemoryMB int     `yaml:"memory_mb"`
	Pids     int     `yaml:"pids"`
	TimeoutS int     `yaml:"timeout_s"`
	OutputKB int     `yaml:"output_kb"`
}

// DefaultCaps returns the limits used when the config omits a field.
func DefaultCaps() Caps {
	return Caps{CPUs: 2, MemoryMB: 2048, Pids: 256, TimeoutS: 120, OutputKB: 256}
}

// Load reads and validates the config at path. Unknown fields are an error:
// a misspelled key would otherwise be dropped and its limit silently ignored.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}

	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &cfg, nil
}

// Validate checks the invariants the gate depends on. Callers map
// ErrImageUnpinned to the image-unpinned reason code and ErrSchema/ErrInvalid
// to a configuration error.
func (c *Config) Validate() error {
	if c.Schema != Schema {
		return fmt.Errorf("%w: want %q, got %q", ErrSchema, Schema, c.Schema)
	}
	if _, err := c.Digest(); err != nil {
		return err
	}
	for i, cmd := range c.Setup {
		if strings.TrimSpace(cmd) == "" {
			return fmt.Errorf("%w: setup[%d] is empty", ErrInvalid, i)
		}
	}
	for key := range c.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") {
			return fmt.Errorf("%w: invalid env key %q", ErrInvalid, key)
		}
	}
	return c.Caps.validate()
}

func (cp Caps) validate() error {
	switch {
	case cp.CPUs <= 0:
		return fmt.Errorf("%w: caps.cpus must be positive", ErrInvalid)
	case cp.MemoryMB <= 0:
		return fmt.Errorf("%w: caps.memory_mb must be positive", ErrInvalid)
	case cp.Pids <= 0:
		return fmt.Errorf("%w: caps.pids must be positive", ErrInvalid)
	case cp.TimeoutS <= 0:
		return fmt.Errorf("%w: caps.timeout_s must be positive", ErrInvalid)
	case cp.OutputKB <= 0:
		return fmt.Errorf("%w: caps.output_kb must be positive", ErrInvalid)
	}
	return nil
}

// Digest returns the pinned digest ("sha256:...") from the image reference.
// It is the value recorded in the verdict so the artifact names the exact image
// that produced it.
func (c *Config) Digest() (string, error) {
	at := strings.LastIndex(c.Image, "@")
	if at <= 0 || at == len(c.Image)-1 {
		return "", fmt.Errorf("%w: %q has no @sha256 digest; pin it with init", ErrImageUnpinned, c.Image)
	}
	digest := c.Image[at+1:]
	if !digestRe.MatchString(digest) {
		return "", fmt.Errorf("%w: %q is not a sha256 digest", ErrImageUnpinned, digest)
	}
	return digest, nil
}

// Write fills in defaults and writes the config to path, creating the directory
// if needed. init calls it with an image the engine already resolved to a
// digest, so a written config is valid by construction.
func (c *Config) Write(path string) error {
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(buf.String()), 0o644)
}

// applyDefaults fills the fields a maintainer may omit. Zero is not a meaningful
// limit, so an absent or zero value both mean "use the default".
func (c *Config) applyDefaults() {
	if c.Schema == "" {
		c.Schema = Schema
	}
	def := DefaultCaps()
	if c.Caps.CPUs == 0 {
		c.Caps.CPUs = def.CPUs
	}
	if c.Caps.MemoryMB == 0 {
		c.Caps.MemoryMB = def.MemoryMB
	}
	if c.Caps.Pids == 0 {
		c.Caps.Pids = def.Pids
	}
	if c.Caps.TimeoutS == 0 {
		c.Caps.TimeoutS = def.TimeoutS
	}
	if c.Caps.OutputKB == 0 {
		c.Caps.OutputKB = def.OutputKB
	}
}
