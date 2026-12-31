# seedflake in CI

## Quick start

Copy the example for your language to `.github/workflows/flaky-tests.yml`:

- [Go](nightly/go.yml)
- [Python](nightly/python.yml)
- [Java, with Maven or Gradle](nightly/java.yml)

Then open the Actions tab, choose "Flaky tests" and click "Run workflow", so that you
do not have to wait for the night.

- **The report** is on the summary page of the run.
- **The logs** of failing runs are in the artifact, for 14 days.
- **The job fails** when seedflake's exit code is not 0, and GitHub then notifies the
  person who last changed the `cron` line. To only collect reports, add
  `continue-on-error: true` to the seedflake step.

The inputs have the names of the command's flags. [action.yml](../action.yml) lists them.

GitHub hides your secrets in the job's log, but not in artifacts. If your tests print
secrets, set `artifact: ""`, above all in a public repository, where anyone who is
signed in to GitHub can download artifacts.

## Why every night and not on every pull request

- **It would blame the wrong person.** Most flaky tests that a pull request runs into were
  there before it. A red check for them teaches people to ignore red checks.
- **It is slow.** 20 runs of a 3-minute suite are up to an hour of waiting per push.
- **One night is only a sample, and nights add up.** Each night uses new seeds, so it
  tries new orders. This is the chance of catching a flaky test, with 20 runs a night:

  | Real failure rate | In one night | Nights for a 95% chance |
  |---|---|---|
  | 5% | 64% | 3 |
  | 2% | 33% | 8 |
  | 1% | 18% | 15 |

  This assumes that runs do not affect each other.

seedflake does fit a pull request that fixes a flaky test. Run it on your own computer or
with the "Run workflow" button, with `target` set to that test's package or file.

## Choosing `runs`

Start with 20. The time is about

    runs x time of one run / how much faster the workers make it

Then pick the most that fits your night, or your budget in a private repository. This is
what a clean result tells you:

| Runs | Would have caught, with 95% probability, a test that fails more than |
|---|---|
| 20 | 14% of the time |
| 50 | 5.8% |
| 100 | 3.0% |
| 300 | 1.0% |

Set `timeout-minutes` of the job above the expected time. A job that reaches it is
cancelled, and seedflake then still reports the runs it has finished.

## Choosing `workers`

Workers help when tests wait, and not when they already keep the processor busy. Two
measurements on a machine with 2 processors:

| Workers | 16 runs of a suite that mostly sleeps | 20 runs of a Go suite that computes |
|---|---|---|
| 1 | 35 s | 15 s |
| 2 | 20 s | 14 s |
| 4 | 12 s | 17 s |
| 8 | 8 s | 19 s |

- **For a suite that takes a second or two, stay with 1 or 2.** Each worker has a start-up
  cost, and [more of them can be slower](../README.md#speed), above all on macOS.
- **Start with 2**, the default. Try 4, and keep it if "Time taken" in the report drops.
- **Use 1 if the tests share something outside the project**, such as a fixed port or a
  database in `services:`. Two runs would fight over it and look flaky.
- **When something is flaky with 2 or more, confirm it with 1.** The report has the
  command. A busy machine also makes tests with short time limits fail more often.

## What GitHub gives you for free

Checked in December 2026. GitHub changes these, so look at
[its billing page](https://docs.github.com/en/billing/concepts/product-billing/github-actions)
too.

**Public repositories:** standard machines are free, with no monthly limit.

**Private repositories** get an amount of money per month. Until October 2026 it was a
number of minutes.

| | GitHub Free | GitHub Pro |
|---|---|---|
| Included per month | $12 | $18 |
| Artifact storage | 500 MB | 1 GB |

On GitHub Free, that is this much if nothing else uses it:

| Machine | Price per minute | Minutes per month | Per night |
|---|---|---|---|
| Linux, x64 | $0.006 | 2,000 | 66 |
| Linux, arm64 (`ubuntu-24.04-arm`) | $0.005 | 2,400 | 80 |
| macOS | $0.062 | 193 | 6 |

Each job is rounded up to a whole minute. Without a payment method, jobs stop when the
amount is used up, so you cannot get a bill. To use less, run once a week with
`cron: "17 2 * * 0"`.

**Other limits:**

- A job can take 6 hours.
- 20 jobs can run at once on GitHub Free, of which 5 on macOS.
- Linux machines have 4 processors in public repositories and 2 in private ones.

## Schedules

- The workflow must be on the default branch, and that is the branch it tests.
- Times are UTC. Add `timezone: Asia/Kolkata` below `cron` for local time.
- Avoid minute 0. Many jobs start then, and GitHub may start yours late or drop it.
- In a public repository, GitHub turns schedules off after 60 days without activity. Turn
  yours on again with `gh workflow enable flaky-tests.yml`.
- Schedules are off in a new fork of a public repository.