# report.json

seedflake writes this file to the `--out` folder after every use, also when the
first run did not work. It is not written when the command itself is wrong or when
no run finished.

## Versions

`schema_version` is **1**. It goes up when a field is removed or changes its
meaning. New fields can appear without a new version, so ignore fields that you do
not know.

## Conventions

- Rates go from 0 to 1 and are rounded to four decimals.
- Runs are counted from 1, as in the terminal report.
- Lists are never `null`. An empty list is `[]`.
- Log paths are relative to the folder that holds `report.json`.

## Top level

| Field | Type | Meaning |
|---|---|---|
| `schema_version` | number | version of this structure |
| `tool.name`, `tool.version` | string | the program that wrote the file |
| `project.path` | string | absolute path of the tested project |
| `project.language` | string | `go`, `java` or `python` |
| `project.target` | string | the `--target` value, or `""` for the whole suite |
| `settings.runs` | number | how many runs were asked for |
| `settings.workers` | number | how many runs happened at once |
| `settings.seed` | number | the base seed; run N used `seed + N - 1` |
| `settings.timeout_seconds` | number | time limit for one run |
| `started_at` | string | start time in UTC, such as `2026-12-31T15:04:05Z` |
| `duration_seconds` | number | how long all the runs took |
| `exit_code` | number | seedflake's exit code, see the README |
| `interrupted` | boolean | true if the user stopped it before all the runs were done |
| `runs.finished` | number | how many runs finished, including broken ones |
| `runs.broken` | list of runs | runs without usable results; not counted in `tests` |
| `runs.timed_out` | list of runs | runs stopped at the time limit; counted as far as they got |
| `counts` | object | how many tests are `flaky`, `failing`, `stable` and `skipped` |
| `detectable_failure_rate` | number or null | see below; null if no run was usable |
| `tests` | list of tests | every test: flaky, then failing, stable and skipped |
| `notes` | list of strings | anything else the user should know |

`detectable_failure_rate` says what a clean result means: a test that fails more
often than this would have failed at least once with 95% probability. It assumes
that the runs do not affect each other.

## A test

| Field | Type | Meaning |
|---|---|---|
| `suite` | string | the Go package, Python file or Java class; in a project with several modules, `module:class`; for a test JVM, the Gradle task |
| `name` | string | the test, with its subtest if it has one; `""` when no single test can be blamed, such as for `TestMain`, `@BeforeAll` or the teardown of a shared pytest fixture |
| `result` | string | `flaky`, `failing`, `stable` or `skipped` |
| `passed`, `failed` | number | in how many runs it did so; skips count as neither |
| `failure_rate` | number or null | `failed / (passed + failed)`; null if it never ran |
| `interval_95.low`, `interval_95.high` | number | 95% Wilson interval of the failure rate; `interval_95` is null if it never ran |
| `messages` | list | failure messages, most common first |
| `messages[].pattern` | string | the message with changing parts replaced: `<n>` a number, `<time>`, `<addr>` a memory address, `<id>` a UUID |
| `messages[].example` | string | the first message with this pattern, unchanged |
| `messages[].count` | number | how many failures had this pattern |
| `failed_runs` | list of runs | the runs in which it failed, in order |
| `repeat_command` | string | repeats the first of those runs; missing if it never failed |

## A run

| Field | Type | Meaning |
|---|---|---|
| `run` | number | the run's number, from 1 |
| `seed` | number | the seed it used |
| `reason` | string | what went wrong; only in `runs.broken` and `runs.timed_out` |
| `log` | string | path of its log; missing if none was saved |

## Example

List the flaky tests and their failure rates with [jq](https://jqlang.org):

```
jq -r '.tests[] | select(.result == "flaky") | "\(.failure_rate) \(.suite) \(.name)"' .seedflake/report.json
```