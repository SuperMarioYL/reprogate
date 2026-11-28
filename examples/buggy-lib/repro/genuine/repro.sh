#!/bin/sh
# Exits 0 when median() is correct, so a non-zero exit is the bug.
cd "${REPROGATE_SRC:-/src}" || exit 1
python3 - <<'PY'
from statslib.stats import median

values = [1, 2, 3, 4]
got = median(values)
assert got == 2.5, "median(%r) = %r, want 2.5" % (values, got)
print("median ok")
PY
