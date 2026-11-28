package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pinnedDigest = "sha256:0f2d3a0a2b9e4c1d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5"

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadPinnedConfig(t *testing.T) {
	path := write(t, `schema: reprogate.config/v1
image: python:3.12-slim@`+pinnedDigest+`
setup:
  - python -m pip install . --no-build-isolation --no-deps --no-index --target /tmp/site
env:
  PYTHONPATH: /tmp/site
caps:
  cpus: 2
  memory_mb: 2048
  pids: 256
  timeout_s: 120
  output_kb: 256
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if digest, err := cfg.Digest(); err != nil || digest != pinnedDigest {
		t.Fatalf("Digest() = %q, %v; want %q", digest, err, pinnedDigest)
	}
	if cfg.Env["PYTHONPATH"] != "/tmp/site" {
		t.Errorf("env = %v, want PYTHONPATH=/tmp/site", cfg.Env)
	}
	if cfg.Caps != (Caps{CPUs: 2, MemoryMB: 2048, Pids: 256, TimeoutS: 120, OutputKB: 256}) {
		t.Errorf("caps = %+v, want the defaults spelled out in the plan", cfg.Caps)
	}
}

func TestLoadRejectsUnpinnedImage(t *testing.T) {
	tests := []struct {
		name  string
		image string // YAML scalar, quoted where a bare colon would break parsing
	}{
		{"tag only", "python:3.12-slim"},
		{"no digest characters", `"python@sha256:"`},
		{"truncated digest", `"python@` + pinnedDigest[:20] + `"`},
		{"wrong algorithm", `"python@md5:0f2d3a0a2b9e4c1d"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := write(t, "schema: reprogate.config/v1\nimage: "+tt.image+"\n")
			if _, err := Load(path); !errors.Is(err, ErrImageUnpinned) {
				t.Fatalf("Load(%s) error = %v, want ErrImageUnpinned", tt.name, err)
			}
		})
	}
}

func TestWriteAppliesDefaultsAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultPath)
	if err := (&Config{Image: "alpine@" + pinnedDigest}).Write(path); err != nil {
		t.Fatalf("Write: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load after Write: %v", err)
	}
	if cfg.Schema != Schema {
		t.Errorf("schema = %q, want %q", cfg.Schema, Schema)
	}
	if cfg.Caps != DefaultCaps() {
		t.Errorf("caps = %+v, want %+v", cfg.Caps, DefaultCaps())
	}
}

func TestLoadRejectsSchemaAndUnknownFields(t *testing.T) {
	if _, err := Load(write(t, "schema: reprogate.config/v2\nimage: alpine@"+pinnedDigest+"\n")); !errors.Is(err, ErrSchema) {
		t.Errorf("wrong schema error = %v, want ErrSchema", err)
	}

	// A misspelled caps key would otherwise be dropped and its limit ignored.
	body := "schema: reprogate.config/v1\nimage: alpine@" + pinnedDigest + "\ncaps:\n  timeout-seconds: 5\n"
	if _, err := Load(write(t, body)); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown field error = %v, want ErrInvalid", err)
	}
}

func TestValidateRejectsBadCapsAndEmptySetup(t *testing.T) {
	cfg := &Config{Schema: Schema, Image: "alpine@" + pinnedDigest, Caps: Caps{CPUs: -1}}
	if err := cfg.Validate(); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "cpus") {
		t.Errorf("Validate() with negative cpus = %v, want ErrInvalid about cpus", err)
	}

	cfg = &Config{Schema: Schema, Image: "alpine@" + pinnedDigest, Setup: []string{"  "}}
	if err := cfg.Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("Validate() with empty setup step = %v, want ErrInvalid", err)
	}
}
