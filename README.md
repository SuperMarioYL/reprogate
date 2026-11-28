<p align="center">
  <img src="https://readme-typing-svg.demolab.com?font=JetBrains+Mono&weight=600&size=28&duration=3200&pause=900&color=2F81F7&center=true&vCenter=true&width=840&lines=Run+the+reproducer+before+you+read+the+report;REPRODUCED+or+NO-REPRO%2C+with+a+reason+code;No+account.+No+server.+One+binary." alt="ReproGate" />
</p>

<p align="center">
  <a href="https://github.com/SuperMarioYL/reprogate/actions/workflows/ci.yml"><img src="https://github.com/SuperMarioYL/reprogate/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/SuperMarioYL/reprogate/releases"><img src="https://img.shields.io/github/v/release/SuperMarioYL/reprogate?sort=semver" alt="Release"></a>
  <img src="https://img.shields.io/badge/go-1.24-00ADD8?logo=go&logoColor=white" alt="Go 1.24">
  <img src="https://img.shields.io/badge/engine-Docker%2C%20digest--pinned-2496ED?logo=docker&logoColor=white" alt="Docker, digest-pinned">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT license"></a>
</p>

**English** | [简体中文](./README.zh-CN.md)

# ReproGate

> A Coding Agent can write a convincing bug report in seconds. Reading one still costs a maintainer twenty minutes.

ReproGate executes the reproducer a report ships with — twice at the reported
commit and once at a control commit, inside a digest-pinned container with no
network — and writes a `REPRODUCED` or `NO-REPRO` verdict with a reason code,
signed when the repository has a key. A maintainer reads one line instead of a
thread, and a human only opens reports the machine has already reproduced.

## The three answers

| Verdict | Exit | Meaning |
| --- | --- | --- |
| `REPRODUCED` | 0 | the claim matched at the reported commit on both repeats, and did not match at the control commit |
| `NO-REPRO` | 2 | the reproducer did not establish the claim: wrong exit or output, also fails at control, flaky, or no valid bundle |
| `ERROR` | 3 | the gate could not answer: no engine, unpinned image, failed setup, or a timeout |

`REPRODUCED` is never a guess. It requires a matched claim at `--at`, a miss at
`--control` (default `<at>^`), and two runs at `--at` that agree on a
normalised signature. A reproducer that flips between runs is `flaky`, not
evidence.

## Why this exists

A well-formed bug report is now free. A Coding Agent writes version, steps,
expected and actual, and a stack trace in seconds, without running anything.
Verification still costs the twenty minutes it always did: check out the code,
follow the steps, discover the bug was invented, mis-transcribed, or already
fixed. In November 2026 Donald Knuth suspended his error bounties because
reports arrived faster than he could read them.

Templates did not fix that. An issue template is a prose contract; a bot
satisfies every field and executes nothing. Text detectors score how a report
reads, not whether the bug exists, and their false positives punish careful
writers, especially non-native ones.

ReproGate moves the requirement from prose to an artifact. The reporter commits
two files — `repro.sh`, which exits 0 when the bug is absent, and
`repro-expect.yaml`, the claim about the failing run — and the machine runs
them on a clean checkout. Treat that bundle as the repo-local Skill you hand
your Agent: writing `repro.sh` is the whole skill, and the gate, not the Agent,
decides whether the claim holds.

## Install

Building needs Go 1.24 or newer. Judging needs a reachable Docker daemon:
`judge` has no host fallback and will not run a reporter's script on your
machine.

```sh
git clone https://github.com/SuperMarioYL/reprogate
cd reprogate
go build -o reprogate ./cmd/reprogate
```

Once v0.1.0 is tagged,
`go install github.com/SuperMarioYL/reprogate/cmd/reprogate@v0.1.0` puts the
same binary in `$(go env GOPATH)/bin`. Each release also carries Linux, macOS
and Windows archives for amd64 and arm64, with a checksum file.

There is nothing else to install: no server, no account, no database.

## Quickstart

The sequence below is the one recorded in the demo. It builds the gate, creates
a two-commit fixture offline, checks the fixture's differential, and judges a
report. Run it from a checkout.

```sh
go build -o reprogate ./cmd/reprogate
export PATH=$PWD:$PATH
bash examples/buggy-lib/make-fixture.sh /tmp/reprogate-demo
```

```text
fixture ready at /tmp/reprogate-demo
  v1 04f9f58
  v2 303ff40
next:
  cd /tmp/reprogate-demo
  reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1
```

Short commit hashes vary per run. The example's own check runs the two bundles
on the host so you can see the fixture is real; this is not the gate:

```sh
bash examples/buggy-lib/check-differential.sh /tmp/reprogate-demo
```

```text
genuine:
  v1 exit=0
  v2 exit=1
plausible:
  v1 exit=0
  v2 exit=0
```

```sh
cd /tmp/reprogate-demo
reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1
```

On the machine that recorded this README there was no reachable Docker daemon,
so the gate failed closed exactly as designed:

```text
ERROR  reason=sandbox-unavailable  verdict=.reprogate/verdict.json
reprogate: sandbox engine failed: exit 125: docker: Cannot connect to the Docker daemon at unix:///Users/yulei/.docker/run/docker.sock. Is the docker daemon running?.
See 'docker run --help'.
```

The process exits 3, and the verdict it wrote is still schema-valid:

```sh
reprogate verify .reprogate/verdict.json
```

```text
ok: ERROR sandbox-unavailable (unsigned; no signature to check)
```

There is no `--dry-run` mode. A dry run would have to execute the bundle, and
executing it outside the sandbox is the one thing the gate refuses to do; the
fail-closed `ERROR` above is the honest result on this host.

With a working daemon on the same fixture, the genuine report returns
`REPRODUCED  reason=claim-matched` with exit 0, and the plausible report
(`--report reports/plausible.md --repro repro/plausible/`) returns `NO-REPRO
reason=expectation-unmet` with exit 2. Those two results are not pasted here
because this host's daemon is down; the commands and the fixture are the same.

### Wire it into a repository

From the repository root:

```sh
reprogate init --image python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
```

```text
pinned python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
wrote .reprogate/config.yaml
wrote .github/workflows/reprogate.yml
wrote .github/ISSUE_TEMPLATE/reprogate-reproducer.md
```

Commit those three files once. `init` also accepts a tag
(`--image python:3.12-slim`): it asks the local engine for the digest and pulls
the image once if absent, which needs a daemon. A digest needs nothing.

## Demo

![Recorded demo: build the gate, create the fixture, show the differential, and watch judge fail closed without Docker](assets/demo.gif)

Recorded with vhs on macOS; [`assets/demo.tape`](./assets/demo.tape) is the
script that produced it. The session shows what this host can actually do:
build the gate, create the fixture, prove the differential on the host, then
watch `judge` refuse to execute anything without a container engine. A missing
daemon is an error, not a reason to run a reporter's script unisolated.

## How it works

One binary, two child processes (`git`, `docker`), no daemon of its own.

```text
reprogate init     resolve image -> digest; write config, workflow, issue form
reprogate judge    claim.Parse -> sandbox.Run x3 -> normalize -> verdict.Build + Sign
reprogate verify   canonical JSON -> SHA-256 -> Ed25519 check
```

`judge` never fetches. It materialises both commits from the local clone with
`git archive` and mounts each checkout read-only at `/src`, with the bundle at
`/repro`. The container comes from the digest in the config and runs as
`65534:65534` with `--network=none`, a read-only root, one writable tmpfs,
`--cap-drop=ALL`, `--security-opt=no-new-privileges`, PID, memory and CPU caps,
a 120-second wall clock, and output truncated at the configured cap. No host
socket is mounted and no host fallback exists.

Setup commands run inside the sandbox before every role, so they must work
offline and must not touch the read-only root. A wrapper script prints a marker
only after the last setup command succeeds; its absence is `setup-failed`, which
distinguishes a broken environment from a reproducer that ran and failed.

Two runs at `--at` must produce the same normalised signature. The
normalisation removes line endings, trailing whitespace, repeated blank lines
and process addresses, and nothing else; a real difference in what the script
printed survives.

## The verdict contract

`REPRODUCED` requires all three:

1. the claim matches at `--at`, on both repeats;
2. the claim does not match at `--control` (default `--at^`);
3. both runs at `--at` share one normalised signature.

| Reason | Outcome | When |
| --- | --- | --- |
| `claim-matched` | `REPRODUCED` | all three conditions above hold |
| `expectation-unmet` | `NO-REPRO` | the run did not produce the claimed exit or output |
| `fails-at-control` | `NO-REPRO` | the reproducer also fails at the control commit |
| `flaky` | `NO-REPRO` | the two runs at `--at` disagreed |
| `bundle-invalid` | `NO-REPRO` | missing report, entrypoint or claim; a symlink in the bundle |
| `setup-failed` | `ERROR` | the setup phase did not complete |
| `timeout` | `ERROR` | the reproducer ran past the wall clock |
| `sandbox-unavailable` | `ERROR` | no engine, unreachable daemon, or the engine refused the flags |
| `image-unpinned` | `ERROR` | the image is a tag or lacks a sha256 digest |

`judge` writes `.reprogate/verdict.json` for every outcome, including the ones
it could not decide. The document records the report digest, the bundle tree
digest, both commit ids, the image digest, every run's exit code and
signature, and the parsed claim. `--format markdown` prints the issue-comment
body the generated workflow posts.

A recorded `ERROR` verdict from this machine:

```json
{
  "schema": "reprogate.verdict/v1",
  "verdict": "ERROR",
  "reason": "sandbox-unavailable",
  "report": {
    "sha256": "d3e9811e603e1306d59f014dfb22accc73fc96cafa301a34b146addb971a71db"
  },
  "bundle": {
    "entrypoint": "repro.sh",
    "sha256": "d11d8ae0326527f5f0d770447931ae135372bb7efb658374f71b20abff101071"
  },
  "subject": {
    "repo": "/private/tmp/reprogate-demo",
    "at": "303ff4042cec050acf9d4d12b05b457528dceab6",
    "control": "04f9f5882994dac02efa04d5439ed4056fd53a02"
  },
  "sandbox": {
    "engine": "docker",
    "image_digest": "sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016",
    "network": "none"
  }
}
```

When a key is configured, `signed` is added: an Ed25519 signature over the
canonical JSON with the signature field cleared, plus a short `key_id`. Editing
any recorded byte afterwards makes `verify` fail. `judge` reads the private key
from `REPROGATE_SIGNING_KEY`; `verify` reads the public key from
`REPROGATE_PUBLIC_KEY` or `--public-key`. The signature proves the artifact was
not edited after that run on that runner; it does not prove the runner was
honest.

## Capabilities and limits

| Works in v0.1.0 | Not in v0.1.0 |
| --- | --- |
| Docker engine with a digest-pinned image | gVisor, Firecracker, macOS seatbelt, Windows job objects |
| Offline setup commands, per role | network-dependent, GUI or hardware reproducers — they return `setup-failed` |
| One image per repository | a multi-image matrix |
| One `--control` ref | regression bisection |
| Claim on exit code and output substrings | a prose-only lane, LLM summaries, duplicate clustering |
| Ed25519 signing with one CI secret | key rotation, KMS, a transparency log |
| `--format markdown` comment body | a hosted service, GitHub App, accounts or billing |

This is a gate for reports, not for code: it admits or refuses a report, and
it never writes to the reporter's branch. Low-volume repositories should keep
reading reports by hand; the economics only change above a certain volume.

## Configuration

`.reprogate/config.yaml` is maintainer-owned and committed once. This is the
file `init` wrote above:

```yaml
schema: reprogate.config/v1
image: python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
caps:
  cpus: 2
  memory_mb: 2048
  pids: 256
  timeout_s: 120
  output_kb: 256
```

| Field | Meaning |
| --- | --- |
| `image` | the sandbox image; a tag is rejected, only `name@sha256:...` loads |
| `setup` | commands run before the reproducer for every role; must be offline and must not write outside `/tmp` |
| `env` | environment for setup and the reproducer; `HOME` defaults to `/tmp` |
| `caps` | CPU, memory, PID, wall-clock and output limits handed to the engine |

The bundle is two files, committed only to the reporter's branch:

```sh
# repro/repro.sh — exits 0 when the bug is absent
cd "${REPROGATE_SRC:-/src}" || exit 1
python3 - <<'PY'
from statslib.stats import median
got = median([1, 2, 3, 4])
assert got == 2.5, "median([1, 2, 3, 4]) = %r, want 2.5" % got
PY
```

```yaml
# repro/repro-expect.yaml — the claim about the failing run
exit_code: nonzero
stderr_contains: AssertionError
```

The workflow and issue form that `init` writes are also shipped:
[`templates/reprogate.yml`](./templates/reprogate.yml) is the workflow a
repository gets, and `internal/cli/init.go` is the only place that renders it.
A missing, non-numeric or repro-less PR number is `bundle-invalid`, not an
error.

## Roadmap

v0.1.0 is the whole contract: one engine, one image, one control ref, one CLI,
one workflow. What comes next is measurement rather than a promise — a page per
reason code, counts of `setup-failed` and `expectation-unmet` over real queues,
and fixtures for offline installs that keep failing in the field. Anything that
needs a server, a second image or a microVM stays out of scope until it ships,
and this section will say so.

## License

MIT. See [LICENSE](./LICENSE).

<p align="center"><sub><a href="./LICENSE">MIT</a> © 2026 SuperMarioYL</sub></p>
