# median() returns 3 for [1, 2, 3, 4] instead of 2.5

Since v2, `statslib.median` returns the upper middle element for an
even-length list. It should return the mean of the two middle elements, so
`median([1, 2, 3, 4])` should be `2.5`.

### What happens, and what you expected instead

Calling `statslib.median([1, 2, 3, 4])` returns `3`. Odd-length input, such as
`median([3, 1, 2])`, still returns `2`.

### Reproducer PR

1

### Steps, versions and logs

Fixture repository, commit `v2`. The bundle asserts the even-length result:

```
$ python3 -c 'from statslib.stats import median; print(median([1, 2, 3, 4]))'
3
```

`repro/repro.sh` exits non-zero with `AssertionError` at `v2` and exits 0 at
`v1`.
