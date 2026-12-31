# seedflake

Retry plugins hide flaky tests. seedflake finds them, measures them, and tells
you how to reproduce them.

A flaky test passes and fails on the same code. seedflake finds them by running
your test suite many times, each time in a different order, and comparing the
results test by test. For each flaky test you get:

- how often it fails, and how far that number can be trusted
- the failure messages, grouped
- the exact command that repeats a failing run

> **Status:** works for Go, Python (pytest) and Java (Maven and Gradle) projects.

## Install

seedflake runs on macOS and Linux. Without Go, this downloads the newest release into
the current folder:

```
os=$(uname -s | tr A-Z a-z)
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fsSL "https://github.com/AviK0928/seedflake/releases/latest/download/seedflake_${os}_$arch.tar.gz" | tar -xz seedflake
```

With Go:

```
go install github.com/AviK0928/seedflake/cmd/seedflake@latest
```

The [releases page](https://github.com/AviK0928/seedflake/releases) has checksums.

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
`seedflake run examples/go-flaky --seed 100`. For the Python example, first run
`uv sync --project examples/python-flaky`. The Java ones are
`examples/java-maven-flaky` and `examples/java-gradle-flaky`.

If a folder holds projects in several languages, say which one you mean with
`--lang`.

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

## GitHub Actions

After the steps that install your language and packages, add:

```yaml
- uses: AviK0928/seedflake@v0.3.0
  with:
    runs: 20
```

The report appears on the summary page of the run, and the step fails if it finds flaky
tests. [docs/ci.md](docs/ci.md) has complete nightly workflows for Go, Python and Java,
advice on `runs` and `workers`, and what it costs in a private repository.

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
- **In a different order each time.** The sections below say what is shuffled in
  each language.
- **One copy, many runs.** A worker uses its copy again and again, so a file that
  one run leaves behind is still there for that worker's next run.
- **Ctrl-C** stops the runs, reports on the ones that finished and removes the
  copies. Pressing it again quits at once.

### Go

`go test` shuffles the tests inside each package. It does not shuffle subtests or
the order of packages.

### Python

You need pytest 7 or newer, and nothing has to be added to your project. seedflake
uses the Python in your project's `.venv` or `venv`. If there is none, it uses
`python3`, which is also the way to use an environment that you activated.

- **Order.** Folders are shuffled, then the files in each, then the classes and
  tests in each file. Tests of one file stay together, as in a normal run. The seed
  also sets `PYTHONHASHSEED`, which decides the order of sets, and Python's `random`.
- **pytest-xdist is turned off**, because a seed could not repeat its order.
- **Retries are turned off**, because they hide flaky tests. This covers
  pytest-rerunfailures.
- **xfail.** A test that fails as expected counts as passed. If it passes, that is
  a failure with `strict=True`. Without it, the report has a note.
- **Shared fixtures.** When the teardown of a class, module or session fixture
  fails, pytest blames the test that ran last. seedflake reports it for the file
  that has the fixture, with "no single test to blame".
- **A file that does not load** makes the whole run a broken run.

### Java

You need Maven or Gradle, and nothing has to be added to your project. seedflake uses
your `mvnw` or `gradlew` if there is one, and `mvn` or `gradle` otherwise. `--target`
takes goals or tasks with their options, such as `--target "verify -pl core"` or
`--target :core:test`, and the default is `test`. If a project has the files of both
tools, the one with a wrapper is used, and otherwise Maven.

- **Order.** With JUnit 5.7 or newer, the test methods are shuffled, and from 5.8 the
  classes too. Classes marked with `@TestMethodOrder` keep their own order.
- **JUnit 4 and TestNG tests are not shuffled**, because they have no order that
  follows a seed. The report says so when a project uses them.
- **Retries do not hide failures.** A test that needed a retry counts as failed.
- **All modules are tested**, also those that depend on a module with failing tests.
- **A failing `@BeforeAll` or `@AfterAll`** is reported for the class, with "no single
  test to blame".
- **Gradle** skips test tasks when nothing changed. seedflake makes them run every
  time, without the build cache, with one test JVM at a time and without a daemon that
  stays.

What a hanging test looks like:

| The test | Maven | Gradle |
|---|---|---|
| can be interrupted, for example in `sleep` or waiting for a queue or a latch | its name, "timed out". The other tests still run | the same |
| cannot be interrupted, for example an endless loop, a `synchronized` deadlock or a read from a socket | only the class's name. Maven writes its reports one class at a time, so the class's other results in that run are lost | its name, "timed out". Tests that would run after it are missing in that run |
| hangs before any test starts | a broken run | a broken run |

The first case works because seedflake gives each test half of `--timeout`. If your
project sets its own `junit.jupiter.execution.timeout.default` in
`junit-platform.properties`, that is used instead.

## Development

```
make lint     # gofmt and go vet
make test     # tests with the race detector
make build    # writes bin/seedflake
make dist     # writes the programs for a release to dist/
```

The tests for Python need pytest. Run `uv sync --project examples/python-flaky`
once, or they are skipped. The tests for Java need Maven, Gradle
and Java 17 or newer.

The parser tests read recordings of real output. To record them again, for example
after upgrading Go, pytest, JUnit or Gradle, run the `record.sh` in the adapter's
`testdata` folder, and `record-gradle.sh` for Gradle.

### Releasing

1. Set the default of `version` in `action.yml`, and the version in the examples in
   `README.md` and `docs/nightly/`. Push, and wait for CI.
2. Push a tag. Its message becomes the release notes:
   `git tag -a v0.3.0 -m "..." && git push origin v0.3.0`

The release workflow does the rest. A tag such as `v0.3.0-rc.1` makes a pre-release.

## License

[MIT](LICENSE)