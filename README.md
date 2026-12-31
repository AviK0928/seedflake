# seedflake

Retry plugins hide flaky tests. seedflake finds them, measures them, and tells
you how to reproduce them.

A flaky test passes and fails on the same code. seedflake is a command-line tool
that will find them in Go, Java and Python projects by running the test suite
many times, each time in a different order, and comparing the results test by
test.

> **Status:** early development. It works for Go projects. Java and Python are not
> supported yet.

## Build

Needs the Go version in [go.mod](go.mod) or newer. Runs on macOS and Linux.

```
make build
./bin/seedflake run --help
```

## Try it

[examples/go-flaky](examples/go-flaky) has tests that are flaky on purpose:

```
./bin/seedflake run examples/go-flaky --seed 100
```

## Usage

```
seedflake run [path] [flags]
```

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

`--out` is accepted but not used yet.

## How it runs your tests

- **In copies.** Each worker gets its own temporary copy of the project, including
  changes you have not committed. Your folder is never written to. The copies
  leave out `.git`, virtual environments, caches and build output. Files outside
  the project folder, such as `../lib`, are not copied, so a project that needs
  them will not build yet.
- **Several at once.** Copies do not separate ports, databases or files outside
  the project. If a flaky test uses one of those, confirm it with `--workers 1`.
- **One copy, many runs.** A worker uses its copy again and again, so a file that
  one run leaves behind is still there for that worker's next run.
- **Ctrl-C** stops the runs, reports on the ones that finished and removes the
  copies. Pressing it again quits at once.

## Development

```
make lint     # gofmt and go vet
make test     # tests with the race detector
make build    # writes bin/seedflake
```

The parser tests read recordings of real `go test` output. To record them again,
for example after upgrading Go, run
`sh internal/adapter/golang/testdata/record.sh`.

## License

[MIT](LICENSE)