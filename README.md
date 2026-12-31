# seedflake

Retry plugins hide flaky tests. seedflake finds them, measures them, and tells
you how to reproduce them.

A flaky test passes and fails on the same code. seedflake finds them by running
your test suite many times, each time in a different order, and comparing the
results test by test. For each flaky test you get:

- how often it fails, and how far that number can be trusted
- the failure messages, grouped
- the exact command that repeats a failing run

> **Status:** works for Go projects. Java and Python are planned.

## Install

Needs Go, and runs on macOS and Linux.

```
go install github.com/AviK0928/seedflake/cmd/seedflake@latest
```

There are also ready-made programs on the
[releases page](https://github.com/AviK0928/seedflake/releases).

## Use

In your project's folder:

```
seedflake run
```

```
seedflake: 2 flaky tests in 20 runs
2 flaky, 1 failing, 5 stable, 1 skipped

Flaky
  example.com/go-flaky TestRegistryStartsEmpty
    failed 10 of 20 runs: 50%, 95% interval 30% to 70%
     10x  users_test.go:51: Count() = 1, want 0
    first failed in run 2, with seed 101
    log:    .seedflake/logs/run-002-seed-101.log
    repeat: seedflake run --seed 101 --runs 1
...
```

To try it on tests that are flaky on purpose, clone this repository and run
`seedflake run examples/go-flaky --seed 100`.

| Flag | Meaning | Default |
|---|---|---|
| `--lang` | `auto`, `go`, `java` or `python` | `auto` |
| `--runs` | how many times to run the suite | `20` |
| `--workers` | how many runs happen at once | `2` |
| `--timeout` | limit for one run of the suite | `10m` |
| `--seed` | base seed; runs use N, N+1, N+2 and so on | random, always printed |
| `--target` | Go packages, a pytest path, or a Maven or Gradle task | whole suite |
| `--out` | folder for reports and failing-run logs | `.seedflake` in the project |

| Exit code | Meaning |
|---|---|
| 0 | No flaky tests found |
| 1 | Flaky tests found, or some whole runs timed out or broke while others worked |
| 2 | Could not run: bad flags, build failure, or language not detected |
| 3 | No flaky tests, but some tests fail every time |

## Reports

The `--out` folder gets:

- `report.json`, for other programs. [docs/report-json.md](docs/report-json.md)
  describes it.
- `report.md`, for people. It suits the summary page of a GitHub Actions job.
- `logs/`, with the output of every run in which something failed, up to 10 MB
  each.

The folder contains its own `.gitignore`, so none of this is committed by
accident. Each use replaces the reports and logs of the one before. That includes
repeating a single run, so add `--out` with another folder to keep both.

In GitHub Actions:

```yaml
- run: go install github.com/AviK0928/seedflake/cmd/seedflake@latest
- run: seedflake run
- if: always()
  run: cat .seedflake/report.md >> "$GITHUB_STEP_SUMMARY"
```

## What the numbers mean

**Failure rate and interval.** A test that failed 5 of 20 runs has a failure rate
of 25%, but 20 runs are a small sample. The 95% interval, 11% to 47%, is the range
of real rates that fit what was seen. It is a Wilson interval, which stays
sensible with few runs.

**A clean result is not proof.** If a test passes 20 of 20 runs, it can still be
flaky. What you know is that a test failing more than 14% of the time would have
been caught with 95% probability. Rarer flakiness needs more runs:

| Real failure rate | Runs for a 95% chance of seeing it |
|---|---|
| 10% | 29 |
| 5% | 59 |
| 2% | 149 |
| 1% | 299 |

**These numbers assume that runs are independent**, so that one run does not affect
the next. Files left behind by a test, a shared database or a busy machine can
break that assumption.

## How it runs your tests

- **In copies.** Each worker gets its own temporary copy of the project, including
  changes you have not committed. The only thing written to your folder is the
  report folder. The copies leave out `.git`, virtual environments, caches and
  build output. Files outside the project folder, such as `../lib`, are not
  copied, so a project that needs them will not build yet.
- **Several at once.** Copies do not separate ports, databases or files outside
  the project. If a flaky test uses one of those, confirm it with `--workers 1`.
- **In a different order each time.** Go shuffles the tests inside each package. It
  does not shuffle subtests or the order of packages.
- **One copy, many runs.** A worker uses its copy again and again, so a file that
  one run leaves behind is still there for that worker's next run.
- **Ctrl-C** stops the runs, reports on the ones that finished and removes the
  copies. Pressing it again quits at once.

## Development

```
make lint     # gofmt and go vet
make test     # tests with the race detector
make build    # writes bin/seedflake
make dist     # writes the programs for a release to dist/
```

The parser tests read recordings of real `go test` output. To record them again,
for example after upgrading Go, run
`sh internal/adapter/golang/testdata/record.sh`.

## License

[MIT](LICENSE)