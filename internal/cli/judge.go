package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/reprogate/internal/claim"
	"github.com/SuperMarioYL/reprogate/internal/config"
	"github.com/SuperMarioYL/reprogate/internal/normalize"
	"github.com/SuperMarioYL/reprogate/internal/sandbox"
	"github.com/SuperMarioYL/reprogate/internal/verdict"
)

const (
	// entrypoint is the one file a bundle must provide; the claim file is named
	// by the claim package.
	entrypoint = sandbox.DefaultEntrypoint

	// engineName is the only executor v0.1 knows. There is no host fallback: a
	// missing engine is an ERROR, never a reason to run the bundle here.
	engineName = sandbox.DefaultEngine

	formatText     = "text"
	formatMarkdown = "markdown"

	// signingKeyEnv carries the repository's Ed25519 private key, the CI secret
	// the plan describes. judge signs only when it is set and fails rather than
	// write a silently unsigned artifact when it is set but unusable.
	signingKeyEnv = "REPROGATE_SIGNING_KEY"

	// atRepeats is how many times the reported commit runs. One run can be a
	// coincidence; two agreeing runs are the minimum the plan accepts.
	atRepeats = 2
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
		Long: "judge reads the report and the reproducer bundle it names, runs the\n" +
			"bundle twice at the reported commit and once at the control commit inside\n" +
			"a digest-pinned, networkless container, and writes " + verdict.DefaultPath + "\n" +
			"with one of the three outcomes. It never runs the bundle on the host.",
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
	if err := signVerdict(doc); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "reprogate:", err)
		return err
	}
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

	bundle, expect, err := inspectBundle(o.repro)
	if err != nil {
		return bundleInvalid(reportSum), err.Error()
	}

	sbInfo := &verdict.Sandbox{Engine: engineName, ImageDigest: digest, Network: verdict.NetworkNone}
	if _, err := exec.LookPath(engineName); err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, nil, sbInfo), fmt.Sprintf("no container engine on PATH: %v", err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, nil, sbInfo), fmt.Sprintf("no git on PATH: %v", err)
	}

	sb, err := sandbox.New(sandbox.Options{
		Image: cfg.Image,
		Setup: cfg.Setup,
		Env:   cfg.Env,
		Caps:  cfg.Caps,
	})
	if err != nil {
		return configError(err), err.Error()
	}

	ws, err := o.workspace()
	if err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, nil, sbInfo), err.Error()
	}

	base, err := os.MkdirTemp("", "reprogate-")
	if err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, ws.subject, sbInfo), fmt.Sprintf("temp checkout: %v", err)
	}
	defer os.RemoveAll(base)

	atDir := filepath.Join(base, "at")
	controlDir := filepath.Join(base, "control")
	if err := exportCommit(ws.repoPath, ws.subject.At, atDir); err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, ws.subject, sbInfo), err.Error()
	}
	if err := exportCommit(ws.repoPath, ws.subject.Control, controlDir); err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, ws.subject, sbInfo), err.Error()
	}

	ctx := context.Background()
	runs := make([]verdict.Run, 0, atRepeats+1)
	observations := make([]claim.Observation, 0, atRepeats)
	for repeat := 1; repeat <= atRepeats; repeat++ {
		res, run, err := runOnce(ctx, sb, "at", atDir, o.repro, repeat)
		if err != nil {
			return gateError(verdict.SandboxUnavailable, reportSum, bundle, ws.subject, sbInfo), err.Error()
		}
		if doc, note := classify(res, reportSum, bundle, ws.subject, sbInfo); doc != nil {
			return doc, note
		}
		runs = append(runs, run)
		observations = append(observations, observation(res))
	}

	controlRes, controlRun, err := runOnce(ctx, sb, "control", controlDir, o.repro, 1)
	if err != nil {
		return gateError(verdict.SandboxUnavailable, reportSum, bundle, ws.subject, sbInfo), err.Error()
	}
	if doc, note := classify(controlRes, reportSum, bundle, ws.subject, sbInfo); doc != nil {
		return doc, note
	}
	runs = append(runs, controlRun)

	matchedAt := make([]bool, len(observations))
	for i, obs := range observations {
		matchedAt[i] = expect.Match(obs)
	}
	claimHeldAt := matchedAt[0] && matchedAt[1]
	claimHeldAtControl := expect.Match(observation(controlRes))

	var reason verdict.Reason
	switch {
	case runs[0].Signature != runs[1].Signature || matchedAt[0] != matchedAt[1]:
		reason = verdict.Flaky
	case !claimHeldAt:
		reason = verdict.ExpectationUnmet
	case claimHeldAtControl:
		reason = verdict.FailsAtControl
	default:
		reason = verdict.ClaimMatched
	}

	doc = verdict.New(reason)
	doc.Report = reportSum
	doc.Bundle = bundle
	doc.Subject = ws.subject
	doc.Sandbox = sbInfo
	doc.Runs = runs
	doc.Claim = &verdict.ClaimResult{Expect: *expect, Matched: claimHeldAt}
	return doc, ""
}

// workspace materialises the two revisions the differential compares. Both are
// resolved in the local clone: judge never fetches.
type workspace struct {
	repoPath string
	subject  *verdict.Subject
}

func (o *judgeOptions) workspace() (*workspace, error) {
	repo, err := repoRoot()
	if err != nil {
		return nil, err
	}
	at, err := resolveCommit(repo, o.at)
	if err != nil {
		return nil, err
	}
	controlRev := strings.TrimSpace(o.control)
	if controlRev == "" {
		controlRev = at + "^"
	}
	control, err := resolveCommit(repo, controlRev)
	if err != nil {
		return nil, fmt.Errorf("resolving control %q: %w", controlRev, err)
	}
	return &workspace{
		repoPath: repo,
		subject:  &verdict.Subject{Repo: repoName(repo), At: at, Control: control},
	}, nil
}

func runOnce(ctx context.Context, sb *sandbox.Sandbox, role, checkout, repro string, repeat int) (sandbox.Result, verdict.Run, error) {
	res, err := sb.Run(ctx, role, checkout, repro)
	if err != nil {
		return res, verdict.Run{}, err
	}
	return res, verdict.Run{
		Role:      role,
		Repeat:    repeat,
		Exit:      res.ExitCode,
		Signature: normalize.Signature(res.ExitCode, res.Stdout, res.Stderr),
		MS:        res.MS,
	}, nil
}

// classify turns a sandbox outcome the gate cannot reason about into an ERROR
// verdict. A failure at the reported commit is not an error; it is data.
func classify(res sandbox.Result, report *verdict.Report, bundle *verdict.Bundle, subject *verdict.Subject, box *verdict.Sandbox) (*verdict.Document, string) {
	switch {
	case res.TimedOut:
		return gateError(verdict.Timeout, report, bundle, subject, box), "the reproducer ran past the wall clock"
	case res.SetupFailed:
		return gateError(verdict.SetupFailed, report, bundle, subject, box), "setup did not complete; the image must carry the build tools and setup must work offline"
	}
	return nil, ""
}

func observation(res sandbox.Result) claim.Observation {
	return claim.Observation{
		ExitCode: res.ExitCode,
		Stdout:   normalize.Stream(res.Stdout),
		Stderr:   normalize.Stream(res.Stderr),
	}
}

// signVerdict binds the document when a key is configured. An unusable key is
// an error rather than an unsigned artifact, because a repository that set the
// secret expects every verdict to be signed.
func signVerdict(doc *verdict.Document) error {
	value := strings.TrimSpace(os.Getenv(signingKeyEnv))
	if value == "" {
		return nil
	}
	key, err := verdict.ParseSigningKey(value)
	if err != nil {
		return fmt.Errorf("%s: %w", signingKeyEnv, err)
	}
	return doc.Sign(key)
}

// configError classifies a config that cannot describe a sandbox.
func configError(err error) *verdict.Document {
	if errors.Is(err, config.ErrImageUnpinned) {
		return verdict.New(verdict.ImageUnpinned)
	}
	return verdict.New(verdict.SandboxUnavailable)
}

// gateError builds an ERROR verdict with the identifying sections attached, so
// a reader can still see which report, bundle and image the gate refused.
func gateError(reason verdict.Reason, report *verdict.Report, bundle *verdict.Bundle, subject *verdict.Subject, box *verdict.Sandbox) *verdict.Document {
	doc := verdict.New(reason)
	doc.Report = report
	doc.Bundle = bundle
	doc.Subject = subject
	doc.Sandbox = box
	return doc
}

// bundleInvalid is the answer for any submission the gate cannot judge: a
// missing report, a missing entrypoint, or a claim it cannot parse. That is a
// NO-REPRO answer, not an ERROR, because only the reporter can fix it.
func bundleInvalid(report *verdict.Report) *verdict.Document {
	doc := verdict.New(verdict.BundleInvalid)
	doc.Report = report
	return doc
}

// inspectBundle checks the two files the bundle contract names, parses the
// claim and hashes the tree. Symlinks are rejected by the hasher, so the digest
// covers exactly the files the reporter committed.
func inspectBundle(dir string) (*verdict.Bundle, *claim.Expect, error) {
	entry := filepath.Join(dir, entrypoint)
	info, err := os.Lstat(entry)
	if err != nil {
		return nil, nil, fmt.Errorf("bundle: %s: %v", entrypoint, err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("bundle: %s is not a regular file", entrypoint)
	}
	expect, err := claim.Parse(filepath.Join(dir, claim.FileName))
	if err != nil {
		return nil, nil, fmt.Errorf("bundle: %w", err)
	}
	sum, err := verdict.HashTree(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("bundle: %w", err)
	}
	return &verdict.Bundle{Entrypoint: entrypoint, SHA256: sum}, expect, nil
}

// repoRoot is the clone the two revisions come from.
func repoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("not inside a git checkout: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// resolveCommit turns a revision into the commit it names, peeling tags. The
// verdict records commits, never the flag strings they came from.
func resolveCommit(repo, rev string) (string, error) {
	if strings.TrimSpace(rev) == "" {
		return "", errors.New("empty revision")
	}
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}").Output()
	if err != nil {
		return "", fmt.Errorf("cannot resolve %q in the local clone", rev)
	}
	return strings.TrimSpace(string(out)), nil
}

// repoName is the origin URL when the clone has one, so a verdict from a fork
// still names the project a maintainer recognises.
func repoName(repo string) string {
	out, err := exec.Command("git", "-C", repo, "remote", "get-url", "origin").Output()
	if err == nil && strings.TrimSpace(string(out)) != "" {
		return strings.TrimSpace(string(out))
	}
	return repo
}

// exportCommit writes the commit's tree into dst. git archive needs no working
// tree, so the decision never depends on the state of the clone's checkout.
func exportCommit(repo, rev, dst string) error {
	cmd := exec.Command("git", "-C", repo, "archive", "--format=tar", rev)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("exporting %s: %v: %s", rev, err, strings.TrimSpace(stderr.String()))
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return extractTar(data, dst)
}

func extractTar(data []byte, dst string) error {
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rel := filepath.Clean(filepath.FromSlash(hdr.Name))
		if rel == "." {
			continue
		}
		if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("archive entry %q escapes the checkout", hdr.Name)
		}
		path := filepath.Join(dst, rel)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			perm := os.FileMode(hdr.Mode).Perm()
			if perm == 0 {
				perm = 0o644
			}
			file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
			if err != nil {
				return err
			}
			if _, err := io.Copy(file, tr); err != nil {
				file.Close()
				return err
			}
			if err := file.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, path); err != nil {
				return err
			}
		}
	}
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
	case verdict.ExpectationUnmet:
		b.WriteString("The reproducer ran, but its exit status and output did not match the claim in " +
			"`repro-expect.yaml`, so the report was not admitted.\n\n")
	case verdict.FailsAtControl:
		b.WriteString("The reproducer also fails at the control commit, so it does not isolate the change " +
			"the report describes.\n\n")
	case verdict.Flaky:
		b.WriteString("Two runs at the reported commit disagreed, so this reproducer is not evidence a " +
			"maintainer can act on.\n\n")
	case verdict.SetupFailed:
		b.WriteString("The sandbox setup did not complete, so nothing was judged. The pinned image must " +
			"carry the build tools and setup must work offline.\n\n")
	case verdict.Timeout:
		b.WriteString("The reproducer ran past the wall clock and was stopped, so nothing was judged.\n\n")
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
