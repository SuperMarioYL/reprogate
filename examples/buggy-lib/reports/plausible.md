# median() crashes on unsorted input

On `v2`, `statslib.median` raises an exception when it receives a list that is
not already sorted. This breaks callers that pass data straight from a
histogram.

### What happens, and what you expected instead

`median([3, 1, 2])` raises `AssertionError`. It should return `2`.

### Reproducer PR

1

### Steps, versions and logs

Fixture repository, commit `v2`. The reproducer checks the unsorted call:

`repro/repro.sh` exits non-zero with `AssertionError` when the bug is present.
