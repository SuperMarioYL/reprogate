package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SuperMarioYL/reprogate/internal/config"
)

const testDigest = "sha256:0f2d3a0a2b9e4c1d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5"

// fakeRunner stands in for the Docker CLI. Every guarantee this package claims
// is visible in the arguments, so the fake is enough to assert them without a
// daemon.
type fakeRunner struct {
	calls []Command
	reply func(ctx context.Context, cmd Command) (Output, error)
}

func (f *fakeRunner) Run(ctx context.Context, cmd Command) (Output, error) {
	f.calls = append(f.calls, cmd)
	return f.reply(ctx, cmd)
}

func testCaps() config.Caps {
	return config.Caps{CPUs: 2, MemoryMB: 2048, Pids: 256, TimeoutS: 5, OutputKB: 256}
}

func newSandbox(t *testing.T, runner Runner, caps config.Caps) *Sandbox {
	t.Helper()
	sb, err := New(Options{
		Image:  "python:3.12-slim@" + testDigest,
		Setup:  []string{"python -m pip install . --no-build-isolation --no-deps --no-index --target /tmp/site"},
		Env:    map[string]string{"PYTHONPATH": "/tmp/site"},
		Caps:   caps,
		Runner: runner,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return sb
}

func replyWith(out Output, err error) func(context.Context, Command) (Output, error) {
	return func(context.Context, Command) (Output, error) { return out, err }
}

func fineRun() func(context.Context, Command) (Output, error) {
	return replyWith(Output{Stdout: []byte("ok\n" + setupDoneMarker + "\n"), ExitCode: 0}, nil)
}

// TestRunCarriesIsolation is the m2 assertion: every flag the verdict depends
// on is present, the mounts are read-only, and the container runs non-root.
func TestRunCarriesIsolation(t *testing.T) {
	fake := &fakeRunner{reply: fineRun()}
	sb := newSandbox(t, fake, testCaps())

	if _, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("engine calls = %d, want 1", len(fake.calls))
	}
	args := fake.calls[0].Args
	joined := strings.Join(args, " ")

	required := []string{
		"run",
		"--rm",
		"--network=none",
		"--read-only",
		"--tmpfs /tmp:rw,exec,nosuid,nodev,mode=1777,size=2048m",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--pids-limit 256",
		"--memory 2048m",
		"--cpus 2",
		"--user 65534:65534",
		"--workdir /src",
		"--volume /tmp/checkout:/src:ro",
		"--volume /tmp/repro:/repro:ro",
		"--entrypoint /bin/sh",
		"--env HOME=/tmp",
		"--env PYTHONPATH=/tmp/site",
		"python:3.12-slim@" + testDigest,
	}
	for _, want := range required {
		if !strings.Contains(joined, want) {
			t.Errorf("docker args are missing %q: %s", want, joined)
		}
	}
	for _, forbidden := range []string{"--privileged", "--network=host", "docker.sock", "/src:rw", "/repro:rw"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("docker args carry %q: %s", forbidden, joined)
		}
	}

	script := args[len(args)-1]
	if args[len(args)-2] != "-c" {
		t.Errorf("script is not passed with -c: %q", args[len(args)-2:])
	}
	for _, want := range []string{"set -e\n", "pip install", "sh '/repro/repro.sh'", setupDoneMarker} {
		if !strings.Contains(script, want) {
			t.Errorf("wrapper script is missing %q:\n%s", want, script)
		}
	}
	if !strings.Contains(joined, "--name reprogate-at-") {
		t.Errorf("container is not named for the role: %s", joined)
	}
}

// TestRunRejectsTag is the digest-pinning assertion: a tag never reaches the
// engine, because a verdict has to name the image that produced it.
func TestRunRejectsTag(t *testing.T) {
	for _, image := range []string{
		"python:3.12-slim",
		"python@sha256:abc",
		"",
	} {
		if _, err := New(Options{Image: image, Caps: testCaps()}); !errors.Is(err, config.ErrImageUnpinned) {
			t.Errorf("New(image=%q) error = %v, want ErrImageUnpinned", image, err)
		}
	}
}

func TestRunStripsSetupMarkerAndKeepsExit(t *testing.T) {
	body := "setup log\nrun output\n"
	fake := &fakeRunner{reply: replyWith(Output{
		Stdout:   []byte(body + "\n" + setupDoneMarker + "\n"),
		ExitCode: 3,
	}, nil)}
	sb := newSandbox(t, fake, testCaps())

	res, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.SetupFailed {
		t.Error("a completed setup was reported as failed")
	}
	if res.ExitCode != 3 {
		t.Errorf("exit = %d, want 3", res.ExitCode)
	}
	if res.Stdout != body {
		t.Errorf("stdout = %q, want %q (marker stripped)", res.Stdout, body)
	}
}

func TestRunReportsSetupFailure(t *testing.T) {
	fake := &fakeRunner{reply: replyWith(Output{
		Stdout:   []byte("ERROR: no index reachable\n"),
		ExitCode: 1,
	}, nil)}
	sb := newSandbox(t, fake, testCaps())

	res, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.SetupFailed {
		t.Error("output without the marker was not reported as a setup failure")
	}
	if !strings.Contains(res.Stdout, "no index") {
		t.Errorf("setup output was not captured: %q", res.Stdout)
	}
}

func TestRunReportsEngineFailure(t *testing.T) {
	tests := []struct {
		name string
		out  Output
	}{
		{"refused caps", Output{ExitCode: 125, Stderr: []byte("docker: Error response from daemon: invalid --pids-limit")}},
		{"daemon down", Output{ExitCode: 1, Stderr: []byte("Cannot connect to the Docker daemon at unix:///var/run/docker.sock")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeRunner{reply: replyWith(tt.out, nil)}
			sb := newSandbox(t, fake, testCaps())
			if _, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro"); !errors.Is(err, ErrEngine) {
				t.Errorf("Run error = %v, want ErrEngine", err)
			}
		})
	}
}

func TestRunWrapsStartError(t *testing.T) {
	fake := &fakeRunner{reply: replyWith(Output{}, errors.New("executable file not found"))}
	sb := newSandbox(t, fake, testCaps())
	if _, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro"); !errors.Is(err, ErrEngine) {
		t.Errorf("Run error = %v, want ErrEngine", err)
	}
}

func TestRunTruncatesToTheCap(t *testing.T) {
	caps := testCaps()
	caps.OutputKB = 1
	body := strings.Repeat("x", 8*1024)
	fake := &fakeRunner{reply: replyWith(Output{
		Stdout: []byte(body + "\n" + setupDoneMarker + "\n"),
		Stderr: []byte(strings.Repeat("e", 8*1024)),
	}, nil)}
	sb := newSandbox(t, fake, caps)

	res, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Truncated {
		t.Error("oversized output was not reported as truncated")
	}
	if len(res.Stdout) != 1024 || res.Stdout != body[len(body)-1024:] {
		t.Errorf("stdout kept %d bytes, want the last 1024 of the stream", len(res.Stdout))
	}
	if len(res.Stderr) != 1024 {
		t.Errorf("stderr kept %d bytes, want 1024", len(res.Stderr))
	}
}

func TestRunTimeoutStopsTheContainer(t *testing.T) {
	caps := testCaps()
	caps.TimeoutS = 1
	fake := &fakeRunner{reply: func(ctx context.Context, cmd Command) (Output, error) {
		if len(cmd.Args) > 0 && cmd.Args[0] == "rm" {
			return Output{}, nil // cleanup after the killed client
		}
		<-ctx.Done()
		return Output{}, ctx.Err()
	}}
	sb := newSandbox(t, fake, caps)

	res, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.TimedOut {
		t.Error("a run past the wall clock was not reported as timed out")
	}
	if len(fake.calls) != 2 {
		t.Fatalf("engine calls = %d, want run + cleanup", len(fake.calls))
	}
	cleanup := fake.calls[1]
	name := fake.calls[0].Args[3]
	if cleanup.Args[0] != "rm" || cleanup.Args[1] != "-f" || cleanup.Args[2] != name {
		t.Errorf("cleanup = %v, want rm -f %s", cleanup.Args, name)
	}
}

func TestConfigEnvOverridesDefaultHome(t *testing.T) {
	fake := &fakeRunner{reply: fineRun()}
	sb, err := New(Options{
		Image:  "alpine@" + testDigest,
		Env:    map[string]string{"HOME": "/work"},
		Caps:   testCaps(),
		Runner: fake,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := sb.Run(context.Background(), "at", "/tmp/checkout", "/tmp/repro"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if joined := strings.Join(fake.calls[0].Args, " "); !strings.Contains(joined, "--env HOME=/work") {
		t.Errorf("config HOME was not honoured: %s", joined)
	}
}
