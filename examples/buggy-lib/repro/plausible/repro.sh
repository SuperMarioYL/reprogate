#!/bin/sh
# Exits 0 when median() is correct. This bundle's claim is wrong: it passes at
# both commits, so the gate answers NO-REPRO expectation-unmet.
cd "${REPROGATE_SRC:-/src}" || exit 1
python3 - <<'PY'
from statslib.stats import median

values = [3, 1, 2]
got = median(values)
assert got == 2, "median(%r) = %r, want 2" % (values, got)
print("median ok")
PY
