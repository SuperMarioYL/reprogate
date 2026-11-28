# buggy-lib

A self-contained fixture for trying ReproGate without a real project. It is a
tiny Python package with one real defect and two reports: one whose reproducer
proves the defect, and one that is fluent and wrong.

```
src-v1/                median() returns 2.5 for [1, 2, 3, 4]
src-v2/                the regression: median() drops the lower middle value
reports/genuine.md     describes the even-length median defect
reports/plausible.md   claims a crash that does not happen
repro/genuine/         repro.sh + repro-expect.yaml, exits 1 at v2 and 0 at v1
repro/plausible/       the same shape, but exits 0 at both commits
make-fixture.sh        builds the two-commit git repository offline
check-differential.sh  runs both bundles on this host, example-only
```

## Build the fixture

```sh
bash examples/buggy-lib/make-fixture.sh /tmp/reprogate-demo
```

The script creates a git repository with tag `v1` (correct), tag `v2`
(regressed), a pinned `.reprogate/config.yaml`, both reports and both bundles.
It needs `git` and nothing else.

## See the differential without a container engine

```sh
bash examples/buggy-lib/check-differential.sh /tmp/reprogate-demo
```

```
genuine:
  v1 exit=0
  v2 exit=1
plausible:
  v1 exit=0
  v2 exit=0
```

This is the example's own check, not the gate: it runs the bundles on the host
so you can confirm the fixture is honest. `reprogate judge` never does that. It
requires a running Docker daemon and refuses to execute anything without one.

## Run it through the gate

From the fixture directory, with a working Docker daemon:

```sh
cd /tmp/reprogate-demo
reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1
reprogate judge --report reports/plausible.md --repro repro/plausible/
```

The genuine report exits 0 with `REPRODUCED`; the plausible one exits 2 with
`NO-REPRO` and reason `expectation-unmet`.

## Why the config looks like this

The fixture's `.reprogate/config.yaml` mounts the checkout at `/src` and sets
`PYTHONPATH=/src`, so `import statslib` reads the committed source directly and
no install step is needed. That keeps the example free of a package index and
of build backends; a packaged project would put its offline install in
`setup:`. `PYTHONDONTWRITEBYTECODE=1` keeps Python from trying to write
`__pycache__` into the read-only checkout.
