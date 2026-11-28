#!/bin/sh
# Build a two-commit fixture repository so ReproGate can be tried end to end.
#
#   bash examples/buggy-lib/make-fixture.sh /tmp/reprogate-demo
#
# v1 has a correct median(); v2 carries a real regression for even-length
# input. The fixture also holds .reprogate/config.yaml, two reports and the
# reproducer bundles they name. No network is used.
#
# Usage: make-fixture.sh <target-dir> [pinned-image]
# The pinned image defaults to the python:3.12-slim digest this repository's
# documentation uses; pass your own name@sha256:... to override it.
set -eu

here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
target=${1:?usage: make-fixture.sh <target-dir> [pinned-image]}
image=${2:-python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016}

rm -rf "$target"
mkdir -p "$target"
cd "$target"
git init -q -b main

commit() {
	git add -A
	git -c user.name='Demo Reporter' -c user.email='reporter@example.invalid' \
		-c commit.gpgsign=false commit -q -m "$1"
}

# v1 -- median() handles odd and even lengths correctly.
cp -R "$here/src-v1/statslib" .
cat >README.md <<'EOF'
# statslib (demo fixture)

Tiny statistics helpers. This repository exists so ReproGate can be tried
without a real project: tag v1 is correct, tag v2 carries a real regression.
EOF
commit "add statslib with a correct median"
git tag v1

# v2 -- the regression, plus the report and bundle a reporter would submit.
rm -rf statslib
cp -R "$here/src-v2/statslib" .
mkdir -p .reprogate reports repro/genuine repro/plausible
cat >.reprogate/config.yaml <<EOF
schema: reprogate.config/v1
image: $image
env:
  PYTHONPATH: /src
  PYTHONDONTWRITEBYTECODE: "1"
caps:
  cpus: 2
  memory_mb: 2048
  pids: 256
  timeout_s: 120
  output_kb: 256
EOF
cp "$here/reports/genuine.md" "$here/reports/plausible.md" reports/
cp "$here/repro/genuine/"* repro/genuine/
cp "$here/repro/plausible/"* repro/plausible/
chmod +x repro/genuine/repro.sh repro/plausible/repro.sh
commit "median(): drop the lower middle value for even-length input"
git tag v2

printf 'fixture ready at %s\n' "$target"
printf '  v1 %s\n' "$(git rev-parse --short v1)"
printf '  v2 %s\n' "$(git rev-parse --short v2)"
printf 'next:\n'
printf '  cd %s\n' "$target"
printf '  reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1\n'
