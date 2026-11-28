// Package sandbox runs a reporter's reproducer inside a digest-pinned
// container. Every guarantee the verdict rests on -- no network, a read-only
// root, a dropped capability set, a non-root user, resource caps and a wall
// clock -- lives in the argument list this package builds. There is no code
// path that runs a bundle on the host, and the engine call sits behind Runner
// so the guarantees can be asserted without a Docker daemon.
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SuperMarioYL/reprogate/internal/config"
)

const (
	// DefaultEngine is the only executor v0.1 knows.
	DefaultEngine = "docker"

	// DefaultEntrypoint is the bundle entrypoint the gate runs.
	DefaultEntrypoint = "repro.sh"

	// DefaultUser runs the container as nobody. The gate never runs as root.
	DefaultUser = "65534:65534"

	// NetworkNone is the only network policy the sandbox offers.
	NetworkNone = "none"

	// containerShell is the interpreter that runs the composed script.
	containerShell = "/bin/sh"

	// Mount targets. The checkout and the bundle are both read-only; the only
	// writable path is the tmpfs that holds the setup target.
	checkoutTarget = "/src"
	reproTarget    = "/repro"
	workDir        = "/src"
	tmpfsTarget    = "/tmp"

	// setupDoneMarker is printed by the wrapper only after every setup command
	// has succeeded. Its absence distinguishes a failed setup from a failed
	// reproducer, which matters because only the latter is evidence.
	setupDoneMarker = "__reprogate_setup_done__"

	// engineCleanupS bounds the best-effort `docker rm -f` after a timeout.
	engineCleanupS = 10
)

// ErrEngine reports that the container engine could not run the sandbox at
// all -- it is missing, the daemon is unreachable, or it refused the flags.
// Callers answer ERROR with reason sandbox-unavailable.
var ErrEngine = errors.New("sandbox engine failed")

// Command is one engine invocation.
type Command struct {
	Name string
	Args []string
}

// Output is what one invocation produced. A non-zero exit status is data, not
// an error: a reproducer that fails is exactly what the gate is looking for.
type Output struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner executes an engine command. Err is reserved for failures to start the
// command or a cancelled context; a command that ran and returned non-zero is
// reported through Output.ExitCode.
type Runner interface {
	Run(ctx context.Context, cmd Command) (Output, error)
}

// ExecRunner runs engine commands as child processes.
type ExecRunner struct{}

// Run implements Runner with os/exec.
func (ExecRunner) Run(ctx context.Context, cmd Command) (Output, error) {
	c := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr

	err := c.Run()
	out := Output{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return out, ctxErr
		}
		out.ExitCode = exitErr.ExitCode()
		return out, nil
	}
	return out, err
}

// Options describe one repository's sandbox. Image must carry a sha256 digest;
// a tag is refused rather than resolved, because a verdict has to name the
// exact image that produced it.
type Options struct {
	Image      string
	Setup      []string
	Env        map[string]string
	Caps       config.Caps
	Entrypoint string
	Engine     string
	Runner     Runner
}

// Result is one run as the sandbox observed it.
type Result struct {
	ExitCode    int
	Stdout      string
	Stderr      string
	SetupFailed bool
	TimedOut    bool
	Truncated   bool
	MS          int64
}

// Sandbox is a configured, reusable container runner.
type Sandbox struct {
	image      string
	setup      []string
	env        map[string]string
	caps       config.Caps
	entrypoint string
	engine     string
	runner     Runner
}

// New validates the options through the config contract -- so a tag, a missing
// cap or an unusable env key is refused here too -- and returns a sandbox.
func New(opts Options) (*Sandbox, error) {
	if opts.Engine == "" {
		opts.Engine = DefaultEngine
	}
	if opts.Entrypoint == "" {
		opts.Entrypoint = DefaultEntrypoint
	}
	probe := &config.Config{
		Schema: config.Schema,
		Image:  opts.Image,
		Setup:  opts.Setup,
		Env:    opts.Env,
		Caps:   opts.Caps,
	}
	if err := probe.Validate(); err != nil {
		return nil, err
	}
	if opts.Runner == nil {
		opts.Runner = ExecRunner{}
	}
	return &Sandbox{
		image:      opts.Image,
		setup:      append([]string(nil), opts.Setup...),
		env:        opts.Env,
		caps:       opts.Caps,
		entrypoint: opts.Entrypoint,
		engine:     opts.Engine,
		runner:     opts.Runner,
	}, nil
}

// Run executes the bundle once against the checkout at checkoutDir. role names
// the container and nothing else. The caps supply the wall clock; a deadline
// already on ctx can only shorten it.
func (s *Sandbox) Run(ctx context.Context, role, checkoutDir, reproDir string) (Result, error) {
	checkout, err := filepath.Abs(checkoutDir)
	if err != nil {
		return Result{}, err
	}
	repro, err := filepath.Abs(reproDir)
	if err != nil {
		return Result{}, err
	}
	name := fmt.Sprintf("reprogate-%s-%d-%d", containerSafe(role), os.Getpid(), time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.caps.TimeoutS)*time.Second)
	defer cancel()

	start := time.Now()
	out, runErr := s.runner.Run(ctx, Command{Name: s.engine, Args: s.args(name, checkout, repro)})
	ms := time.Since(start).Milliseconds()

	if runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// The client was killed, but the container can outlive it. Stop and
			// remove it so the wall clock is real.
			s.removeContainer(name)
			return s.finish(out, ms, true, false), nil
		}
		return Result{}, fmt.Errorf("%w: %v", ErrEngine, runErr)
	}

	stdout, setupDone := stripSetupMarker(string(out.Stdout))
	if !setupDone && isEngineFailure(out.ExitCode, string(out.Stderr)) {
		return Result{}, fmt.Errorf("%w: exit %d: %s", ErrEngine, out.ExitCode, strings.TrimSpace(string(out.Stderr)))
	}
	out.Stdout = []byte(stdout)
	return s.finish(out, ms, false, !setupDone), nil
}

// removeContainer stops whatever the killed client left behind. Failure is not
// reported: the container is named, so an operator can clean it up, and the
// run's answer is a timeout either way.
func (s *Sandbox) removeContainer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), engineCleanupS*time.Second)
	defer cancel()
	_, _ = s.runner.Run(ctx, Command{Name: s.engine, Args: []string{"rm", "-f", name}})
}

// finish applies the output cap and packages the run.
func (s *Sandbox) finish(out Output, ms int64, timedOut, setupFailed bool) Result {
	limit := s.caps.OutputKB * 1024
	stdout, cutOut := truncate(string(out.Stdout), limit)
	stderr, cutErr := truncate(string(out.Stderr), limit)
	return Result{
		ExitCode:    out.ExitCode,
		Stdout:      stdout,
		Stderr:      stderr,
		SetupFailed: setupFailed,
		TimedOut:    timedOut,
		Truncated:   cutOut || cutErr,
		MS:          ms,
	}
}

// args builds the engine invocation. Order is fixed so the same decision
// always produces the same command.
func (s *Sandbox) args(name, checkout, repro string) []string {
	args := []string{
		"run",
		"--rm",
		"--name", name,
		"--network=" + NetworkNone,
		"--read-only",
		"--tmpfs", tmpfsTarget + ":rw,exec,nosuid,nodev,mode=1777,size=" + strconv.Itoa(s.caps.MemoryMB) + "m",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--pids-limit", strconv.Itoa(s.caps.Pids),
		"--memory", strconv.Itoa(s.caps.MemoryMB) + "m",
		"--cpus", strconv.FormatFloat(s.caps.CPUs, 'f', -1, 64),
		"--user", DefaultUser,
		"--workdir", workDir,
		"--volume", checkout + ":" + checkoutTarget + ":ro",
		"--volume", repro + ":" + reproTarget + ":ro",
		"--entrypoint", containerShell,
	}
	for _, key := range s.envKeys() {
		args = append(args, "--env", key+"="+s.envValue(key))
	}
	args = append(args, s.image, "-c", s.script())
	return args
}

// envKeys is the fixed environment: the config's keys in sorted order, with
// HOME pointed at the writable tmpfs when the config does not set it. The host
// environment is never inherited by the container.
func (s *Sandbox) envKeys() []string {
	keys := make([]string, 0, len(s.env)+1)
	haveHome := false
	for key := range s.env {
		keys = append(keys, key)
		if key == "HOME" {
			haveHome = true
		}
	}
	if !haveHome {
		keys = append(keys, "HOME")
	}
	sort.Strings(keys)
	return keys
}

func (s *Sandbox) envValue(key string) string {
	if key == "HOME" {
		if value, ok := s.env["HOME"]; ok {
			return value
		}
		return "/tmp"
	}
	return s.env[key]
}

// script is the wrapper the container runs: setup under `set -e`, then the
// reporter's entrypoint, then a marker line. The marker is the last line of
// stdout, so it survives tail truncation, and it is stripped before the output
// is recorded.
func (s *Sandbox) script() string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, cmd := range s.setup {
		b.WriteString(cmd)
		b.WriteString("\n")
	}
	b.WriteString("set +e\n")
	b.WriteString("sh ")
	b.WriteString(shellQuote(filepath.Join(reproTarget, s.entrypoint)))
	b.WriteString("\ncode=$?\n")
	b.WriteString("printf '\\n%s\\n' ")
	b.WriteString(shellQuote(setupDoneMarker))
	b.WriteString("\nexit $code\n")
	return b.String()
}

// stripSetupMarker removes the trailing marker line. Its presence is the proof
// that every setup command succeeded; its absence means the wrapper stopped
// before the reproducer ran.
func stripSetupMarker(stdout string) (string, bool) {
	trailer := "\n" + setupDoneMarker + "\n"
	if !strings.HasSuffix(stdout, trailer) {
		return stdout, false
	}
	return strings.TrimSuffix(stdout, trailer), true
}

// isEngineFailure tells a container-engine refusal (docker run itself failed,
// exit 125, or the daemon is unreachable) from a setup command that failed.
func isEngineFailure(exit int, stderr string) bool {
	if exit == 125 {
		return true
	}
	for _, msg := range []string{
		"Error response from daemon",
		"Cannot connect to the Docker daemon",
		"docker: ",
	} {
		if strings.Contains(stderr, msg) {
			return true
		}
	}
	return false
}

// truncate keeps the last limit bytes. A reproducer's evidence is usually the
// failure message at the end of its output, so the tail is what the gate keeps.
func truncate(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	return s[len(s)-limit:], true
}

// containerSafe keeps a role usable in a container name.
func containerSafe(role string) string {
	var b strings.Builder
	for _, r := range role {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "run"
	}
	return b.String()
}

// shellQuote wraps a value in single quotes for /bin/sh.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
