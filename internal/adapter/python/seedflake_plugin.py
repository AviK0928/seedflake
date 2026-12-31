"""The part of seedflake that runs inside pytest.

seedflake writes this file and settings.json into a temporary folder and loads
it with "pytest -p seedflake_plugin". It does two jobs: it shuffles the tests,
and it appends one line of JSON to events.jsonl each time something happens. A
line is on disk before the next test starts, so a run that is killed still tells
us what it did.
"""

import faulthandler
import json
import os
import random
import signal
import sys

import pytest

HERE = os.path.dirname(os.path.abspath(__file__))
MAX_TEXT = 32 * 1024  # most characters kept of one failure's output
MAX_MESSAGE = 200

with open(os.path.join(HERE, "settings.json"), encoding="utf-8") as settings_file:
    SETTINGS = json.load(settings_file)

# Unbuffered, so that every line is written at once. It stays open, because a
# test may replace open() with a fake while we still have lines to write.
events = open(os.path.join(HERE, "events.jsonl"), "ab", buffering=0)

# When seedflake stops a run it sends SIGTERM first. Python then writes down what
# every thread was doing, even if it is stuck, and exits as usual. A child
# process made by fork must not do the same.
stacks = open(os.path.join(HERE, "stacks.txt"), "wb")
faulthandler.register(signal.SIGTERM, file=stacks, all_threads=True, chain=True)
os.register_at_fork(after_in_child=lambda: faulthandler.unregister(signal.SIGTERM))

shared_seen = set()  # places whose shared fixtures have been reported
teardown_errors = []  # the errors of the current teardown, each with its shared fixture


def write(event, **fields):
    fields["event"] = event
    events.write(json.dumps(fields).encode("ascii") + b"\n")


# --- Make sure that the copy is tested, and not the original -----------------


def inside(path, folder):
    return path == folder or path.startswith(folder + os.sep)


def in_project(path):
    """Whether path is the user's own code. Their .venv does not count."""
    path = os.path.realpath(path)
    return inside(path, os.path.realpath(SETTINGS["project"])) and not inside(path, os.path.realpath(sys.prefix))


def to_copy(path):
    """Return the same place in the copy, if path is in the user's project."""
    if not in_project(path):
        return path
    relative = os.path.relpath(os.path.realpath(path), os.path.realpath(SETTINGS["project"]))
    return os.path.normpath(os.path.join(SETTINGS["workspace"], relative))


def use_copy():
    """Redirect imports from the user's project to the copy.

    A project installed in its own virtual environment, as "uv sync" and "pip
    install -e" do, is imported from its original folder, wherever pytest runs.
    """
    moved = []
    for i, path in enumerate(sys.path):
        if path and to_copy(path) != path:
            sys.path[i] = to_copy(path)
            moved.append(sys.path[i])
    # setuptools sometimes uses a table of packages in place of a path.
    for name, module in list(sys.modules.items()):
        if name.startswith("__editable__"):
            table = getattr(module, "MAPPING", {})
            for package in table:
                table[package] = to_copy(table[package])
    # Python programs that the tests start need the same.
    if moved:
        os.environ["PYTHONPATH"] = os.pathsep.join(moved + [os.environ.get("PYTHONPATH", "")])


use_copy()


# --- Settings and order ------------------------------------------------------


XDIST_OFF = (
    "pytest-xdist was turned off. It decides the order while the tests run, so a seed could not "
    "repeat it. seedflake runs whole suites in parallel instead."
)
RETRIES_OFF = "Retries by pytest-rerunfailures were not allowed to hide failures: only first attempts count."


def stop_retries(option):
    # force_reruns also wins over marks on tests, but old versions lack it. For
    # those, pytest_runtest_logreport counts a "rerun" as a failure.
    option.reruns = option.force_reruns = 0
    write("note", text=RETRIES_OFF)


def setting(config, name):
    """Return a value from the project's configuration file, if pytest knows it."""
    try:
        return config.getini(name)
    except (KeyError, ValueError):
        return None


@pytest.hookimpl(tryfirst=True)
def pytest_configure(config):
    """Runs once, after pytest has read its options and before it collects."""
    seed = SETTINGS["seed"]
    random.seed(seed)  # for tests that use random without a seed of their own

    option, plugins = config.option, config.pluginmanager
    if plugins.hasplugin("xdist"):
        if option.dist != "no" or option.numprocesses:
            write("note", text=XDIST_OFF)
        option.dist, option.tx, option.numprocesses = "no", [], 0
    if plugins.hasplugin("rerunfailures") and (option.reruns or setting(config, "reruns")):
        stop_retries(option)
    if hasattr(option, "randomly_seed"):
        option.randomly_seed = seed  # pytest-randomly shuffles too


@pytest.hookimpl(tryfirst=True)
def pytest_collection_modifyitems(config, items):
    """Runs once, when all the tests are known. Changing items changes the order.

    We go first, so that pytest and other plugins can still move tests that must
    be together or in a fixed order.
    """
    items[:] = shuffled(items, random.Random(SETTINGS["seed"]))

    if config.pluginmanager.hasplugin("rerunfailures"):
        if any(item.get_closest_marker("flaky") for item in items):
            stop_retries(config.option)


def shuffled(items, rng, depth=1):
    """Shuffle the folders, then the files in each, then the classes and tests.

    Tests in one file stay together. Mixing files would set up their shared
    fixtures again and again, which a normal run never does.
    """
    groups = {}
    for item in items:
        # listchain gives the path to the test: session, folder, file, class, test.
        groups.setdefault(item.listchain()[depth], []).append(item)
    order = list(groups.items())
    rng.shuffle(order)
    result = []
    for node, group in order:
        result += group if group[0] is node else shuffled(group, rng, depth + 1)
    return result


# --- Results -----------------------------------------------------------------


def pytest_collectreport(report):
    """Runs after each file or folder is searched for tests."""
    if report.failed:
        write("collect_error", id=report.nodeid, output=report.longreprtext[:MAX_TEXT])


def pytest_internalerror(excrepr):
    """Runs when pytest or a plugin crashes."""
    write("internal_error", output=str(excrepr)[:MAX_TEXT])


def pytest_runtest_logstart(nodeid):
    """Runs before a test's setup."""
    write("start", id=nodeid)


@pytest.hookimpl(tryfirst=True)
def pytest_runtest_makereport(item, call):
    """Runs after each stage of a test, while its exception is still available.

    It returns None, which tells pytest to go on and build the real report.
    """
    teardown_errors.clear()
    if call.when == "teardown" and call.excinfo is not None:
        error = call.excinfo.value
        # When several teardowns fail together, pytest puts them in a group.
        grouped = shared_fixture(error) is None and getattr(error, "exceptions", None)
        for error in grouped or [error]:
            teardown_errors.append((shared_fixture(error), error))


def pytest_runtest_logreport(report):
    """Runs with the report of each stage: setup, call and teardown."""
    errors = teardown_errors if report.when == "teardown" else []
    own = [error for fixture, error in errors if fixture is None]
    for fixture, error in errors:
        # Whatever the report says: if the last test is marked xfail, pytest
        # counts this failure as expected too.
        if fixture is not None:
            write("shared", id=place(fixture), outcome="failed", message=shared_message(fixture, error), output=output(report))
    if errors and not own:
        return  # the test itself did nothing wrong

    failed = report.outcome not in ("passed", "skipped")  # also "rerun"
    if hasattr(report, "context") and not failed:
        return  # a subtest; it matters only if it makes its test fail
    result = {"outcome": "failed" if failed else report.outcome}
    if failed:
        result["message"] = describe(own[0]) if own else message(report)
        result["output"] = output(report)
    if hasattr(report, "wasxfail"):
        # An xfail test that pytest was told not to run is an ordinary skip.
        result["xfail"] = "[NOTRUN]" not in report.wasxfail
    write("stage", id=report.nodeid, when=report.when, seconds=report.duration, **result)


def pytest_runtest_logfinish(nodeid):
    """Runs after a test's teardown."""
    write("finish", id=nodeid)


def pytest_fixture_post_finalizer(fixturedef):
    """Runs after a fixture is torn down, also when that failed."""
    if fixturedef.scope != "function" and place(fixturedef) not in shared_seen:
        shared_seen.add(place(fixturedef))
        write("shared", id=place(fixturedef), outcome="passed")


def pytest_sessionfinish():
    """Runs once, after the last test."""
    for name, module in sorted(sys.modules.items()):
        path = getattr(module, "__file__", None)
        if isinstance(path, str) and in_project(path):
            write("note", text="The tests imported %s from your project folder, not from the copy." % name)
            return


def shared_fixture(error):
    """Return the fixture whose teardown raised error, if tests share it.

    pytest blames such a failure on whichever test ran last. Because we shuffle,
    that is a different test each time, and each would look flaky.
    """
    fixture = None
    trace = error.__traceback__
    while trace is not None:
        owner = trace.tb_frame.f_locals.get("self")
        if type(owner).__name__ == "FixtureDef":
            fixture = owner
        trace = trace.tb_next
    return fixture if fixture is not None and fixture.scope != "function" else None


def place(fixturedef):
    """Return the file that a fixture belongs to."""
    code = getattr(fixturedef.func, "__code__", None)
    if code is not None and inside(os.path.realpath(code.co_filename), os.path.realpath(SETTINGS["workspace"])):
        return os.path.relpath(os.path.realpath(code.co_filename), os.path.realpath(SETTINGS["workspace"]))
    # setup_module, setUpClass and similar: the file or class they are in.
    return getattr(fixturedef, "baseid", "").split("::")[0] or fixturedef.func.__module__


def message(report):
    """Return a failure's reason on one line, with its place in the code."""
    crash = getattr(report.longrepr, "reprcrash", None)
    if crash is not None:
        # The traceback leaves out unittest's own code, and crash does not.
        entries = getattr(getattr(report.longrepr, "reprtraceback", None), "reprentries", None) or [None]
        shown = getattr(entries[-1], "reprfileloc", None) or crash
        return located(shown.path, shown.lineno, crash.message)
    lines = report.longreprtext.splitlines()
    # pytest marks the lines that explain an error with an E.
    return first_line([line[1:] for line in lines if line.startswith("E  ")] or lines)


def describe(error):
    """Return the same for an exception that has no report of its own."""
    trace = error.__traceback__
    while trace.tb_next is not None:
        trace = trace.tb_next
    return located(trace.tb_frame.f_code.co_filename, trace.tb_lineno, "%s: %s" % (type(error).__name__, error))


def shared_message(fixture, error):
    # pytest gives setup_module, tearDownClass and similar a private name.
    name = "" if fixture.argname.startswith("_") else " of fixture '%s'" % fixture.argname
    return "shared teardown%s: %s" % (name, describe(error))


def located(path, line, text):
    return "%s:%d: %s" % (os.path.basename(path), line, first_line(text.splitlines()))


def first_line(lines):
    """Return the first line that says something. The rest holds details."""
    lines = [" ".join(line.split()) for line in lines if line.strip()] or [""]
    if lines[0].endswith(":") and len(lines) > 1:
        return (lines[0] + " " + lines[1])[:MAX_MESSAGE]
    return lines[0][:MAX_MESSAGE]


def output(report):
    """Return a failure's traceback, and what the test printed."""
    parts = [report.longreprtext]
    parts += ["--- %s ---\n%s" % section for section in report.sections]
    return "\n".join(parts)[:MAX_TEXT]