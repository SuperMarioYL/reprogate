# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## v0.1.0 — 2026-11-29

The first release. One binary, one workflow, no server.

### m1 — define the contract

- Bundle and claim schemas: `repro/repro.sh` plus `repro/repro-expect.yaml`
  with `exit_code`, `stdout_contains` and `stderr_contains`.
- Config loader for `.reprogate/config.yaml` that rejects an image tag in place
  of a digest, unknown keys and non-positive caps.
- Expectation matcher and `reprogate init`, which resolves the image to a
  digest and writes the config, the issue-triggered workflow and the issue form.
- `judge` fails closed: without a container engine it writes a schema-valid
  `ERROR` verdict with reason `sandbox-unavailable` and exits 3 without
  executing the bundle.

### m2 — run isolated

- Docker runner with digest pinning, `--network=none`, a read-only root, one
  writable tmpfs, `--cap-drop=ALL`, `--security-opt=no-new-privileges`, a PID
  limit, memory and CPU caps, a 120 s wall clock and output truncation.
- A setup phase that runs before the reproducer for every role, with a marker
  that distinguishes a failed setup from a failed reproducer.
- An unpinned image is refused with `image-unpinned` and exit 3; a missing
  daemon is `sandbox-unavailable`, never a host fallback.

### m3 — bind the verdict

- Two-role differential: two runs at the reported commit and one at the control
  commit (default `<at>^`).
- Normalisation of line endings, trailing whitespace, blank-line runs and
  process addresses, so two identical runs share a signature.
- Reason codes `claim-matched`, `expectation-unmet`, `fails-at-control`,
  `flaky`, `setup-failed`, `timeout`, `sandbox-unavailable`, `image-unpinned`
  and `bundle-invalid`, mapped to exit codes 0, 2 and 3.
- Ed25519 signing of `.reprogate/verdict.json` and `reprogate verify`, which
  rejects a document edited after signing.

### m4 — ship the demo

- `examples/buggy-lib`, a two-commit fixture with one genuine and one plausible
  report, built offline by `make-fixture.sh`.
- A recorded terminal demo in `assets/demo.gif` and its source in
  `assets/demo.tape`.
- English README and a Simplified Chinese sibling, both cross-linked.
- Release workflow that publishes linux, darwin and windows binaries for amd64
  and arm64 with checksums.
