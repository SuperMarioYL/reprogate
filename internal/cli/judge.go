package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/reprogate/internal/claim"
	"github.com/SuperMarioYL/reprogate/internal/config"
	"github.com/SuperMarioYL/reprogate/internal/verdict"
)

const (
	// entrypoint is the one file a bundle must provide; the claim file is named
	// by the claim package.
	entrypoint = "repro.sh"

	// engineName is the only executor v0.1 knows. There is no host fallback: a
	// missing engine is an ERROR, never a reason to run the bundle here.
	engineName = "docker"

	formatText     = "text"
	formatMarkdown = "markdown"
)

// ExitError tells main to exit with Code after the command has already
// reported its outcome. It keeps the verdict's 0/2/3 contract out of the error
// text a maintainer reads.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// NewJudgeCmd builds `reprogate judge`: the admission decision for one report
// and the reproducer bundle it names. It always writes a verdict, and exits 0
// for REPRODUCED, 2 for NO-REPRO and 3 for ERROR.
func NewJudgeCmd() *cobra.Command {
	opts := &judgeOptions{}
	cmd := &cobra.Command{
		Use:   "judge",
		Short: "Run a report's reproducer and write a verdict",
		Long: "judge reads the report and the reproducer bundle it names, checks the\n" +
			"bundle's claim, and writes " + verdict.DefaultPath + " with one of the\n" +
			"three outcomes. It never runs the bundle on the host.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return opts.run(cmd) },
	}
	f := cmd.Flags()
	f.StringVar(&opts.report, "report", "", "path to the report text (the issue body)")
	f.StringVar(&opts.repro, "repro", "", "path to the reproducer bundle (the repro/ directory)")
	f.StringVar(&opts.at, "at", "HEAD", "commit the report names")
	f.StringVar(&opts.control, "control", "", "control commit (default: <at>^)")
	f.StringVar(&opts.format, "format", formatText, "output format: text or markdown")
	_ = cmd.MarkFlagRequired("report")
	_ = cmd.MarkFlagRequired("repro")
	return cmd
}

type judgeOptions struct {
	report  string
	repro   string
	at      string
	control string
	format  string
}

func (o *judgeOptions) run(cmd *cobra.Command) error {
	switch o.format {
	case formatText, formatMarkdown:
	default:
		return fmt.Errorf("unknown --format %q: want %s or %s", o.format, formatText, formatMarkdown)
	}

	doc, note := o.decide()
	if err := doc.Write(verdict.DefaultPath); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "reprogate:", err)
		return &ExitError{Code: 3}
	}

	if o.format == formatMarkdown {
		fmt.Fprint(cmd.OutOrStdout(), markdown(doc))
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "%s  reason=%s  verdict=%s\n", doc.Verdict, doc.Reason, verdict.DefaultPath)
	}
	if note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "reprogate:", note)
	}

	if code := doc.ExitCode(); code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}

// decide reaches the verdict. note carries the detail behind a refusal or an
// error to stderr; the document itself stays schema-bound.
func (o *judgeOptions) decide() (doc *verdict.Document, note string) {
	cfg, err := config.Load(config.DefaultPath)
	if err != nil {
		return configError(err), err.Error()
	}
	digest, err := cfg.Digest()
	if err != nil {
		return configError(err), err.Error()
	}

	report, err := os.ReadFile(o.report)
	if err != nil {
		return bundleInvalid(nil), fmt.Sprintf("reading report: %v", err)
	}
	reportSum := &verdict.Report{SHA256: verdict.HashBytes(report)}

	bundle, err := inspectBundle(o.repro)
	if err != nil {
		return bundleInvalid(reportSum), err.Error()
	}

	sandbox := &verdict.Sandbox{Engine: engineName, ImageDigest: digest, Network: verdict.NetworkNone}
	if _, err := exec.LookPath(engineName); err != nil {
		doc := verdict.New(verdict.SandboxUnavailable)
		doc.Report, doc.Bundle, doc.Sandbox = reportSum, bundle, sandbox
		return doc, fmt.Sprintf("no container engine on PATH: %v", err)
	}

	// From here the only way to answer is to run the reporter's script inside
	// the sandbox. This build carries no container runner and has no host
	// fallback, so the gate says it cannot answer instead of guessing.
	doc = verdict.New(verdict.SandboxUnavailable)
	doc.Report, doc.Bundle, doc.Sandbox = reportSum, bundle, sandbox
	return doc, "the container runner is not part of this build"
}

// configError classifies a config that cannot describe a sandbox.
func configError(err error) *verdict.Document {
	if errors.Is(err, config.ErrImageUnpinned) {
		return verdict.New(verdict.ImageUnpinned)
	}
	return verdict.New(verdict.SandboxUnavailable)
}

// bundleInvalid is the answer for any submission the gate cannot judge: a
// missing report, a missing entrypoint, or a claim it cannot parse. That is a
// NO-REPRO answer, not an ERROR, because only the reporter can fix it.
func bundleInvalid(report *verdict.Report) *verdict.Document {
	doc := verdict.New(verdict.BundleInvalid)
	doc.Report = report
	return doc
}

// inspectBundle checks the two files the bundle contract names and hashes the
// tree. Symlinks are rejected by the hasher, so the digest covers exactly the
// files the reporter committed.
func inspectBundle(dir string) (*verdict.Bundle, error) {
	entry := filepath.Join(dir, entrypoint)
	info, err := os.Lstat(entry)
	if err != nil {
		return nil, fmt.Errorf("bundle: %s: %v", entrypoint, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("bundle: %s is not a regular file", entrypoint)
	}
	if _, err := claim.Parse(filepath.Join(dir, claim.FileName)); err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	sum, err := verdict.HashTree(dir)
	if err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	return &verdict.Bundle{Entrypoint: entrypoint, SHA256: sum}, nil
}

// markdown is the issue comment body --format markdown emits. It states the
// outcome, what the submitter can do about a refusal, and the digests a
// maintainer can compare with the uploaded artifact.
func markdown(d *verdict.Document) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** - `%s`\n\n", d.Verdict, d.Reason)
	switch d.Reason {
	case verdict.BundleInvalid:
		b.WriteString("No runnable reproducer was found, so this report was not admitted. " +
			"Commit only `repro/` (`repro.sh` and `repro-expect.yaml`) to a branch, open a pull request, " +
			"and put its number in the Reproducer PR field.\n\n")
	case verdict.SandboxUnavailable, verdict.ImageUnpinned:
		b.WriteString("The gate could not build its sandbox, so nothing was judged. " +
			"This is a repository setup problem, not a problem with the report.\n\n")
	}
	if d.Report != nil {
		fmt.Fprintf(&b, "- report sha256: `%s`\n", d.Report.SHA256)
	}
	if d.Bundle != nil {
		fmt.Fprintf(&b, "- bundle `%s` sha256: `%s`\n", d.Bundle.Entrypoint, d.Bundle.SHA256)
	}
	if d.Sandbox != nil {
		fmt.Fprintf(&b, "- image: `%s`\n", d.Sandbox.ImageDigest)
	}
	if len(d.Runs) > 0 {
		b.WriteString("\n| role | repeat | exit | ms |\n| --- | --- | --- | --- |\n")
		for _, run := range d.Runs {
			fmt.Fprintf(&b, "| %s | %d | %d | %d |\n", run.Role, run.Repeat, run.Exit, run.MS)
		}
	}
	fmt.Fprintf(&b, "\nVerdict: `%s`\n", verdict.DefaultPath)
	return b.String()
}
