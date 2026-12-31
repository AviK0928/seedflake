# How each language works

Nothing has to be added to your project in any language. [The README](../README.md)
describes what they have in common.

## Go

`go test` shuffles the tests inside each package. It does not shuffle subtests or
the order of packages.

## Python

You need pytest 7 or newer. seedflake uses the Python in your project's `.venv` or
`venv`. If there is none, it uses `python3`, which is also the way to use an environment
that you activated.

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

## Java

You need Maven or Gradle. seedflake uses your `mvnw` or `gradlew` if there is one, and
`mvn` or `gradle` otherwise. `--target` takes goals or tasks with their options, such as
`--target "verify -pl core"` or `--target :core:test`, and the default is `test`. If a
project has the files of both tools, the one with a wrapper is used, and otherwise Maven.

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