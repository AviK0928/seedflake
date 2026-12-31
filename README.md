# seedflake

**Retry plugins hide flaky tests. seedflake finds them, measures them, and tells you how
to repeat them.**

A flaky test passes and fails on the same code. seedflake runs your test suite many
times, each time in a different order, and compares the results test by test. It works
for Go, Python (pytest) and Java (Maven and Gradle) projects, without changing them.

```
$ seedflake run examples/go-flaky --seed 100

seedflake: 2 flaky tests in 20 runs
2 flaky, 1 failing, 5 stable, 1 skipped

Flaky
  example.com/go-flaky TestRegistryStartsEmpty
    failed 10 of 20 runs: 50%, 95% interval 30% to 70%
     10x  users_test.go:51: Count() = 1, want 0
    first failed in run 2, with seed 101
    log:    examples/go-flaky/.seedflake/logs/run-002-seed-101.log
    repeat: seedflake run examples/go-flaky --seed 101 --runs 1
...
```

For each flaky test you get:

- how often it fails, and how far that number can be trusted
- the failure messages, grouped
- the command that repeats a failing run in the same order

## Quickstart

seedflake runs on macOS and Linux.

**1. Install it**, with Go:

```
go install github.com/AviK0928/seedflake/cmd/seedflake@latest
```

or without Go, into the current folder:

```
os=$(uname -s | tr A-Z a-z)
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fsSL "https://github.com/AviK0928/seedflake/releases/latest/download/seedflake_${os}_$arch.tar.gz" | tar -xz seedflake
```

**2. Run it** in your project's folder:

```
seedflake run
```

**3. Read the report.** It is on your screen and in the `.seedflake` folder. Copy the
`repeat:` line of a flaky test to run that failing order again.

To see it find something, clone this repository and run
`seedflake run examples/go-flaky --seed 100`. Those tests are flaky on purpose.

## In GitHub Actions

After the steps that install your language and packages, add:

```yaml
- uses: AviK0928/seedflake@v0.3.0
  with:
    runs: 20
```

The report appears on the summary page of the run, and the step fails if it finds flaky
tests. [docs/ci.md](docs/ci.md) has complete nightly workflows for Go, Python and Java,
and explains why this belongs in a nightly job.

## How it works

```mermaid
flowchart TD
    A[seedflake run] --> B[Detect Go, Python or Java]
    B --> C[Copy the project, once for each worker]
    C --> D{Run the suite once, alone}
    D -->|does not build| E[Stop with exit code 2]
    D -->|works| F[Run the rest in parallel, each with its own seed]
    F --> G[Read the results of each run, test by test]
    G --> H[Count passes and failures, group the messages]
    H --> I[Terminal, report.md, report.json and logs]
```

- **In copies.** Each worker has its own temporary copy of the project, including changes
  you have not committed. The only thing written to your folder is the report folder.
- **In a different order each time.** Run 1 uses the base seed, run 2 the next number,
  and so on. [docs/languages.md](docs/languages.md) says what is shuffled in each language.
- **Hanging tests are stopped** at the time limit, with every process they started. The
  results up to then count.
- **Ctrl-C** stops the runs, reports on the ones that finished and removes the copies.
  Pressing it again quits at once.

## What it found on real projects

### RedisGo: a flaky test that CI had missed

[RedisGo](https://github.com/AviK0928/RedisGo) is my Redis-compatible server, and its CI
was green. In GitHub Actions, seedflake reported this:

```
github.com/AviK0928/RedisGo/internal/server TestPipelining
  failed 1 of 10 runs: 10%, 95% interval 1.8% to 40%
    1x  pipeline_test.go:37: dial: dial tcp 127.0.0.1:16380: connect: connection refused
```

The tests always used the same port, and two copies of the suite were running at once.
With `--workers 1` the failure was gone, which pointed to the cause. Now each test
[uses a free port](https://github.com/AviK0928/RedisGo/commit/5af13f0). After that, 300
runs with 4 workers had no failures. So a test that fails more than 1% of the time there
would have been caught with 95% probability.

### AnkiDroid: nothing found, on a large project

60 runs of [AnkiDroid](https://github.com/ankidroid/Anki-Android)'s `:common` module, with
119 tests, found nothing flaky. A test there that fails more than 4.9% of the time would
have been caught with 95% probability. Most of those tests use JUnit 4, so they were
repeated but not shuffled.

## What the numbers mean

**Failure rate and interval.** A test that failed 5 of 20 runs has a failure rate of 25%,
but 20 runs are a small sample. The 95% interval, 11% to 47%, is the range of real rates
that fit what was seen. It is a Wilson interval, which stays sensible with few runs.

**A clean result is not proof.** If a test passes 20 of 20 runs, it can still be flaky.
What you know is that a test failing more than 14% of the time would have been caught
with 95% probability. Rarer flakiness needs more runs:

| Real failure rate | Runs for a 95% chance of seeing it |
|---|---|
| 10% | 29 |
| 5% | 59 |
| 2% | 149 |
| 1% | 299 |

**These numbers assume that runs are independent**, so that one run does not affect the
next. Files left behind by a test, a shared database or a busy machine can break that.

## Speed

20 runs of RedisGo's 70 tests on an Apple M5 Pro with 18 cores. One run takes less than a
second. Each time is the middle one of three, measured with
[scripts/bench.sh](scripts/bench.sh).

| Workers | Time for 20 runs | Speed-up | Best possible |
|---|---|---|---|
| 1 | 17.9 s | 1.0x | 1.0x |
| 2 | 16.8 s | 1.1x | 1.8x |
| 4 | 22.7 s | 0.8x | 3.3x |
| 8 | 33.3 s | 0.5x | 5.0x |

**More workers made this suite slower.** What I found:

- **The first run happens alone**, to check that the project builds. The other 19 come in
  rounds, which gives the "best possible" column.
- **Each worker has a start-up cost.** Go builds the test programs again for each copy.
  macOS then seems to check every new program before it starts: the five programs took
  2.5 seconds to start the first time, and 0.02 seconds the second time. For 4 workers
  that adds up to about 10 seconds, so the checks seem to happen one after another.
- **Each run has a smaller one.** `go test` builds its programs for every run. The same
  five, built again, took 0.7 seconds to start.

More workers help when there are many runs or the suite is slow. 300 runs with 4 workers
took 177 seconds. That is 102 runs a minute, against 67 for one worker in the table. On
Linux, the programs started in 0.01 seconds.

## Design decisions

- **Each language is an adapter.** An adapter describes the command to run and reads the
  results. Time limits, killing, copying and statistics exist once, for all languages.
  Adding Python changed two lines of code outside its own package.
- **Copies of the folder, not `git worktree`,** so that you test what is on your disk,
  including changes you have not committed.
- **Results are saved during the run.** pytest and Gradle write their reports only at the
  end, so a hanging test would leave nothing. A small plugin for each, built into the
  program, writes a line when a test starts and when it ends.
- **Whole process groups are killed.** Stopping only the first process would leave test
  servers and Gradle's daemon running.
- **The first run is a check.** Repeating a broken build 20 times helps nobody.
- **Uncertainty is always shown.** Every rate has an interval, and every clean result says
  what it could have missed.
- **Only Go's standard library**, so there is one file to install and nothing to update.

## Limitations

- **Copies do not separate ports, databases or files outside the project.** Two runs can
  fight over them and look flaky. Confirm with `--workers 1`.
- **A seed repeats the order, not the timing.** A test that fails because of a race may
  pass when you repeat it.
- **JUnit 4 and TestNG tests are not shuffled.** They are still repeated, and the report
  says so.
- **The copies have no `.git`.** If your build or tests call `git`, put the copies inside
  an empty repository:

  ```
  mkdir -p ~/seedflake-tmp && git -C ~/seedflake-tmp init
  git -C ~/seedflake-tmp commit --allow-empty -m "for seedflake"
  TMPDIR=~/seedflake-tmp seedflake run
  ```

- **Files outside the project folder**, such as `../lib`, are not copied.
- **A worker uses its copy again**, so a file that one run leaves behind is still there for
  the next.
- **Windows is not supported.**

## Compared with retry plugins

pytest-rerunfailures, Surefire's `rerunFailingTestsCount`, Gradle's test-retry plugin and
`gotestsum --rerun-fails` run a failed test again, and accept it if it passes.

| | Retry plugin | seedflake |
|---|---|---|
| Purpose | Get this build green | Find and fix the flaky tests |
| When | In every build | Separately, for example every night |
| Runs again | Tests that just failed | The whole suite, every time |
| Finds a flaky test that passed today | No | Yes, with enough runs |
| Finds tests that depend on the order | Not on purpose | Yes, by shuffling |
| Failure rate | No, at most a count of retried tests | Yes, with an interval |
| Cost | Little | Many runs of the suite |

They solve different problems, and you can use both: retries keep people working today,
and seedflake tells you what to fix. Some retry plugins can also report what they retried.
Surefire counts it as "Flakes", and Gradle's plugin can fail the build for it. While
seedflake runs, it turns retries off or counts them as failures.

## Reference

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

The `--out` folder gets `report.md` for people, `report.json` for programs
([described here](docs/report-json.md)), and `logs/` with the output of every run in which
something failed, up to 10 MB each. It has its own `.gitignore`. Each use replaces the
reports of the one before, so add `--out` with another folder to keep both.

## Development

```
make lint     # gofmt and go vet
make test     # tests with the race detector
make build    # writes bin/seedflake
make dist     # writes the programs for a release to dist/
```

The tests for Python need pytest. Run `uv sync --project examples/python-flaky` once, or
they are skipped. The tests for Java need Maven, Gradle and Java 17 or newer.

The parser tests read recordings of real output. To record them again, for example after
upgrading Go, pytest, JUnit or Gradle, run the `record.sh` in the adapter's `testdata`
folder, and `record-gradle.sh` for Gradle.

### Releasing

1. Set the default of `version` in `action.yml`, and the version in the examples in
   `README.md` and `docs/nightly/`. Push, and wait for CI.
2. Push a tag. Its message becomes the release notes:
   `git tag -a v0.3.0 -m "..." && git push origin v0.3.0`

The release workflow does the rest. A tag such as `v0.3.0-rc.1` makes a pre-release.

## License

[MIT](LICENSE)