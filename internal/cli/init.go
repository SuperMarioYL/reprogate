package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/reprogate/internal/config"
)

// The three files init owns. The config path comes from the config package so
// there is one place that names it.
const (
	workflowPath      = ".github/workflows/reprogate.yml"
	issueTemplatePath = ".github/ISSUE_TEMPLATE/reprogate-reproducer.md"
)

// NewInitCmd builds `reprogate init`. version is the running binary's release
// version; the generated workflow installs the published gate at that version,
// never a copy built from the reported branch.
func NewInitCmd(version string) *cobra.Command {
	opts := &initOptions{version: version}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Pin the image and write the gate config, workflow and issue template",
		Long: "init resolves the image to a digest, then writes .reprogate/config.yaml,\n" +
			"the issue-triggered workflow that runs the gate on every report, and the\n" +
			"issue template that requires a reproducer pull request.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return opts.run(cmd) },
	}
	f := cmd.Flags()
	f.StringVar(&opts.image, "image", "", "container image to pin; a tag is resolved to its digest")
	f.BoolVar(&opts.force, "force", false, "overwrite files that already exist")
	_ = cmd.MarkFlagRequired("image")
	return cmd
}

type initOptions struct {
	image   string
	force   bool
	version string
}

// asset is one file init writes besides the config, which config.Write owns.
type asset struct {
	path string
	body string
}

func (o *initOptions) run(cmd *cobra.Command) error {
	image, err := pin(strings.TrimSpace(o.image))
	if err != nil {
		return err
	}
	cfg := &config.Config{Image: image}
	assets := []asset{
		{workflowPath, renderWorkflow(o.version)},
		{issueTemplatePath, issueTemplate},
	}
	written := []string{config.DefaultPath}
	for _, a := range assets {
		written = append(written, a.path)
	}

	// Refuse before writing anything, so a half-initialised repo never appears.
	if !o.force {
		for _, path := range written {
			existing, err := exists(path)
			if err != nil {
				return err
			}
			if existing {
				return fmt.Errorf("%s already exists; pass --force to overwrite", path)
			}
		}
	}

	// Write fills in the schema and the default caps, and validates before it
	// touches the file, so a written config is always loadable.
	if err := cfg.Write(config.DefaultPath); err != nil {
		return err
	}
	for _, a := range assets {
		if err := writeFile(a.path, a.body); err != nil {
			return err
		}
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "pinned %s\n", image)
	for _, path := range written {
		fmt.Fprintf(out, "wrote %s\n", path)
	}
	return nil
}

func exists(path string) (bool, error) {
	switch _, err := os.Stat(path); {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

func writeFile(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

// pin returns ref pinned to a digest. A reference that already carries one is
// taken as given; a tag or bare name is resolved against the local engine,
// which init is the one place allowed to pull.
func pin(ref string) (string, error) {
	if ref == "" {
		return "", errors.New("--image is empty")
	}
	probe := &config.Config{Schema: config.Schema, Image: ref}
	if _, err := probe.Digest(); err == nil {
		return ref, nil
	} else if strings.Contains(ref, "@") {
		return "", err
	}
	return resolveDigest(ref)
}

func resolveDigest(ref string) (string, error) {
	if _, err := exec.LookPath(engineName); err != nil {
		return "", fmt.Errorf("resolving %q to a digest needs %s: %v (or pass name@sha256:...)", ref, engineName, err)
	}

	digests, err := repoDigests(ref)
	if err != nil || len(digests) == 0 {
		// Not present locally, or present but never pulled from a registry:
		// pull once, as init is expected to do.
		if out, pullErr := exec.Command(engineName, "pull", ref).CombinedOutput(); pullErr != nil {
			return "", fmt.Errorf("pulling %q: %v: %s", ref, pullErr, strings.TrimSpace(string(out)))
		}
		if digests, err = repoDigests(ref); err != nil {
			return "", err
		}
	}

	digest, err := pickDigest(ref, digests)
	if err != nil {
		return "", err
	}
	if _, err := (&config.Config{Schema: config.Schema, Image: digest}).Digest(); err != nil {
		return "", err
	}
	return digest, nil
}

func repoDigests(ref string) ([]string, error) {
	out, err := exec.Command(engineName, "image", "inspect", "--format", "{{json .RepoDigests}}", ref).Output()
	if err != nil {
		return nil, err
	}
	var digests []string
	if err := json.Unmarshal(out, &digests); err != nil {
		return nil, fmt.Errorf("reading RepoDigests for %q: %v", ref, err)
	}
	return digests, nil
}

// pickDigest chooses the digest recorded for the repository ref names. An image
// can carry several RepoDigests when it was retagged, so the sorted first match
// wins and init stays deterministic.
func pickDigest(ref string, digests []string) (string, error) {
	sorted := append([]string(nil), digests...)
	sort.Strings(sorted)
	repo := repoOf(ref)
	for _, digest := range sorted {
		if repoOf(digest) == repo {
			return digest, nil
		}
	}
	if len(sorted) == 1 {
		return sorted[0], nil
	}
	return "", fmt.Errorf("cannot tell which digest belongs to %q among %v", ref, sorted)
}

// repoOf strips a tag or digest from a reference, keeping any registry port.
func repoOf(ref string) string {
	if at := strings.Index(ref, "@"); at >= 0 {
		ref = ref[:at]
	}
	if colon := strings.LastIndex(ref, ":"); colon > strings.LastIndex(ref, "/") {
		ref = ref[:colon]
	}
	return ref
}

func renderWorkflow(version string) string {
	return strings.ReplaceAll(workflowTemplate, "__TOOL_VERSION__", releaseTag(version))
}

// releaseTag is the module version the workflow installs. A development build
// has no tag, so it installs the latest release rather than an invalid version.
func releaseTag(version string) string {
	tag := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if tag == "" || tag == "dev" {
		return "latest"
	}
	return "v" + tag
}

// workflowTemplate is fixed in v0.1 because each default it overrides would
// silently defeat the gate: a depth-1 checkout has no <at>^, a ref-name control
// is a tag the action would not fetch, a non-zero step fails the job instead of
// completing a verdict, and the hidden verdict file is skipped by the default
// artifact paths. __TOOL_VERSION__ is replaced with the running release.
const workflowTemplate = `# Generated by reprogate init. The reporter commits repro/ to a branch, opens a
# pull request and puts its number in the issue's Reproducer PR field; this job
# reads that branch and never writes to it.
name: reprogate

on:
  issues:
    types: [opened, edited, reopened]

permissions:
  contents: read
  issues: write

jobs:
  judge:
    runs-on: ubuntu-latest
    steps:
      # The report is the issue body itself: no API read and no extra scope.
      - name: Capture the report and the reproducer PR
        id: capture
        env:
          ISSUE_BODY: ${{ github.event.issue.body }}
        run: |
          mkdir -p "$RUNNER_TEMP/reprogate"
          printf '%s\n' "$ISSUE_BODY" > "$RUNNER_TEMP/reprogate/issue.md"
          pr=$(printf '%s\n' "$ISSUE_BODY" | awk '
            /^### Reproducer PR/ { field = 1; next }
            field && /^### / { exit }
            field && /^[[:space:]]*[0-9]+[[:space:]]*$/ { gsub(/[^0-9]/, ""); print; exit }
          ')
          echo "pr=$pr" >> "$GITHUB_OUTPUT"

      # refs/pull/<n>/head is the reporter's branch. fetch-depth 0 and tags are
      # required: the default control is <at>^, and a control such as v1 is a tag.
      - uses: actions/checkout@v4
        with:
          ref: ${{ steps.capture.outputs.pr != '' && format('refs/pull/{0}/head', steps.capture.outputs.pr) || '' }}
          fetch-depth: 0
          fetch-tags: true

      - uses: actions/setup-go@v5
        with:
          go-version: stable

      # Install the published gate, never a copy built from the reported branch.
      - name: Install reprogate
        run: |
          go install github.com/SuperMarioYL/reprogate/cmd/reprogate@__TOOL_VERSION__
          echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"

      # A missing, non-numeric or repro-less PR is bundle-invalid (exit 2), not
      # an error: point judge at an empty directory and let it decide.
      - name: Select the bundle
        id: bundle
        run: |
          if [ -n "${{ steps.capture.outputs.pr }}" ] && [ -d repro ]; then
            echo "dir=repro" >> "$GITHUB_OUTPUT"
          else
            mkdir -p "$RUNNER_TEMP/reprogate/no-repro"
            echo "dir=$RUNNER_TEMP/reprogate/no-repro" >> "$GITHUB_OUTPUT"
          fi

      # GitHub fails the job on any non-zero step, so without continue-on-error
      # exit 2 would surface as a failed run instead of a completed verdict.
      - name: Judge
        id: judge
        continue-on-error: true
        run: |
          code=0
          reprogate judge \
            --report "$RUNNER_TEMP/reprogate/issue.md" \
            --repro "${{ steps.bundle.outputs.dir }}" \
            --format markdown > "$RUNNER_TEMP/reprogate/comment.md" || code=$?
          echo "code=$code" >> "$GITHUB_OUTPUT"
          cat "$RUNNER_TEMP/reprogate/comment.md"

      # The verdict lives in a dot-directory; the default artifact path skips it.
      - uses: actions/upload-artifact@v4
        if: steps.judge.outputs.code != ''
        with:
          name: reprogate-verdict
          path: .reprogate/verdict.json
          include-hidden-files: true
          if-no-files-found: warn

      - name: Post the verdict
        if: steps.judge.outputs.code != ''
        env:
          GH_TOKEN: ${{ github.token }}
        run: gh issue comment "${{ github.event.issue.number }}" --body-file "$RUNNER_TEMP/reprogate/comment.md"

      - name: Mark triage-ready
        if: steps.judge.outputs.code == '0'
        env:
          GH_TOKEN: ${{ github.token }}
        run: gh issue edit "${{ github.event.issue.number }}" --add-label triage-ready

      # A broken gate must be visible; only exit 3 re-raises.
      - name: Fail the run when the gate errored
        if: steps.judge.outputs.code == '3'
        run: |
          echo "reprogate could not complete: see the comment above" >&2
          exit 1
`

// issueTemplate is the report form. The Reproducer PR heading is what the
// workflow reads, so the number must be alone on the line below it.
const issueTemplate = "" +
	"---\n" +
	"name: Bug report (reproducer required)\n" +
	"about: A defect with a reproducer pull request, checked before a maintainer reads it\n" +
	"---\n" +
	"\n" +
	"<!-- A runnable reproducer is required. A report without one is answered\n" +
	"NO-REPRO (bundle-invalid) and is not reviewed. -->\n" +
	"\n" +
	"**Commit only `repro/` to a branch, open a pull request, and put its number\n" +
	"in the Reproducer PR field below.** The bundle holds two files:\n" +
	"\n" +
	"- `repro.sh` - the entrypoint; it exits 0 when the bug is absent.\n" +
	"- `repro-expect.yaml` - the claim: `exit_code` (`nonzero` or a number),\n" +
	"  and optionally `stdout_contains` and `stderr_contains`.\n" +
	"\n" +
	"Check the pair first with `reprogate judge --report issue.md --repro repro/`.\n" +
	"[ReproGate](https://github.com/SuperMarioYL/reprogate) reads your branch and\n" +
	"never writes to it.\n" +
	"\n" +
	"### Reproducer PR\n" +
	"\n" +
	"<!-- the pull request number, alone on this line -->\n" +
	"\n" +
	"### What happens, and what you expected instead\n" +
	"\n" +
	"### Steps, versions and logs\n" +
	""
