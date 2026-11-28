package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SuperMarioYL/reprogate/internal/config"
)

const testDigest = "sha256:0f2d3a0a2b9e4c1d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5"

func runInit(t *testing.T, args ...string) error {
	t.Helper()
	cmd := NewInitCmd("0.1.0")
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.Execute()
}

// TestInitWritesAssets is the golden check for init: a digest-pinned config the
// loader accepts, and a workflow that carries every setting the gate depends on.
func TestInitWritesAssets(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	if err := runInit(t, "--image", "python:3.12-slim@"+testDigest); err != nil {
		t.Fatalf("init: %v", err)
	}

	cfg, err := config.Load(filepath.Join(dir, config.DefaultPath))
	if err != nil {
		t.Fatalf("written config does not load: %v", err)
	}
	digest, err := cfg.Digest()
	if err != nil {
		t.Fatalf("written image is not pinned: %v", err)
	}
	if digest != testDigest {
		t.Errorf("digest = %q, want %q", digest, testDigest)
	}
	if cfg.Caps != config.DefaultCaps() {
		t.Errorf("caps = %+v, want %+v", cfg.Caps, config.DefaultCaps())
	}

	workflow := readFile(t, filepath.Join(dir, workflowPath))
	required := []string{
		"on:\n  issues:",
		"refs/pull/{0}/head", // the reporter's branch, not the default branch
		"fetch-depth: 0",     // --at^ must exist
		"fetch-tags: true",   // --control v1 must exist
		"continue-on-error: true",
		`echo "code=$code" >> "$GITHUB_OUTPUT"`,
		"path: .reprogate/verdict.json",
		"include-hidden-files: true",
		"gh issue comment",
		"triage-ready",
		"steps.judge.outputs.code == '3'",
		"go install github.com/SuperMarioYL/reprogate/cmd/reprogate@v0.1.0",
	}
	for _, want := range required {
		if !strings.Contains(workflow, want) {
			t.Errorf("workflow is missing %q", want)
		}
	}

	issue := readFile(t, filepath.Join(dir, issueTemplatePath))
	for _, want := range []string{"### Reproducer PR", "repro.sh", "repro-expect.yaml", "bundle-invalid"} {
		if !strings.Contains(issue, want) {
			t.Errorf("issue template is missing %q", want)
		}
	}
}

func TestInitRefusesOverwriteWithoutForce(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	if err := runInit(t, "--image", "alpine@"+testDigest); err != nil {
		t.Fatalf("first init: %v", err)
	}
	before := readFile(t, filepath.Join(dir, workflowPath))

	err := runInit(t, "--image", "alpine@"+testDigest)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second init error = %v, want an already-exists refusal", err)
	}
	if after := readFile(t, filepath.Join(dir, workflowPath)); after != before {
		t.Error("a refused run still rewrote the workflow")
	}

	if err := runInit(t, "--image", "alpine@"+testDigest, "--force"); err != nil {
		t.Fatalf("init --force: %v", err)
	}
}

func TestPinKeepsDigestAndRejectsBadOnes(t *testing.T) {
	pinned := "alpine@" + testDigest
	got, err := pin(pinned)
	if err != nil {
		t.Fatalf("pin(%q): %v", pinned, err)
	}
	if got != pinned {
		t.Errorf("pin(%q) = %q, want the reference unchanged", pinned, got)
	}

	for _, bad := range []string{
		"alpine@sha256:abc",
		"alpine@md5:0f2d3a0a2b9e4c1d",
		"",
	} {
		if _, err := pin(bad); err == nil {
			t.Errorf("pin(%q) accepted an unpinned reference", bad)
		}
	}
}

// TestShippedWorkflowTemplateMatchesInit keeps templates/reprogate.yml honest:
// it is the file init writes for the version in VERSION, so a reader who copies
// it by hand gets the same workflow the binary would generate.
func TestShippedWorkflowTemplateMatchesInit(t *testing.T) {
	version, err := os.ReadFile(filepath.Join("..", "..", "VERSION"))
	if err != nil {
		t.Fatalf("reading VERSION: %v", err)
	}
	shipped, err := os.ReadFile(filepath.Join("..", "..", "templates", "reprogate.yml"))
	if err != nil {
		t.Fatalf("reading templates/reprogate.yml: %v", err)
	}
	want := renderWorkflow(strings.TrimSpace(string(version)))
	if string(shipped) != want {
		t.Errorf("templates/reprogate.yml differs from what init writes for %s; regenerate it from internal/cli/init.go", strings.TrimSpace(string(version)))
	}
}

func TestReleaseTag(t *testing.T) {
	tests := map[string]string{
		"0.1.0":   "v0.1.0",
		"v0.1.0":  "v0.1.0",
		"dev":     "latest",
		"":        "latest",
		" 1.2.3 ": "v1.2.3",
	}
	for version, want := range tests {
		if got := releaseTag(version); got != want {
			t.Errorf("releaseTag(%q) = %q, want %q", version, got, want)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(body)
}
