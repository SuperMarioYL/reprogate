#!/bin/sh
# Example-only differential check. It runs the two demo reproducers on this
# host against both commits and prints their exit codes.
#
# This is NOT the gate. `reprogate judge` never runs a bundle on the host; it
# needs a container engine. This script exists so a reader can see that the
# fixture really is a two-commit differential without Docker.
#
# Usage: check-differential.sh <fixture-dir>
set -eu

root=${1:?usage: check-differential.sh <fixture-dir>}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for rev in v1 v2; do
	mkdir -p "$work/$rev"
	git -C "$root" archive "$rev" | tar -x -C "$work/$rev"
done

for bundle in genuine plausible; do
	printf '%s:\n' "$bundle"
	for rev in v1 v2; do
		code=0
		REPROGATE_SRC="$work/$rev" PYTHONPATH="$work/$rev" \
			PYTHONDONTWRITEBYTECODE=1 \
			sh "$root/repro/$bundle/repro.sh" >/dev/null 2>&1 || code=$?
		printf '  %s exit=%s\n' "$rev" "$code"
	done
done
