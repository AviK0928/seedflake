import os

import pytest

import users


def current_seed():
    """Return the seed that seedflake gave Python, or None in a plain pytest run.

    Reading the seed makes the flaky tests here repeatable: the same seed always
    gives the same result.
    """
    seed = os.environ.get("PYTHONHASHSEED", "")
    return int(seed) if seed.isdigit() else None


# Stable: always passes.
@pytest.mark.parametrize(
    ("age", "want"),
    [
        pytest.param(10, False, id="child"),
        pytest.param(18, True, id="just turned 18"),
        pytest.param(40, True, id="older"),
    ],
)
def test_is_adult(age, want):
    assert users.is_adult(age) == want


# Stable, but it leaves a user behind in the shared registry.
def test_register():
    before = users.count()
    users.register("ana")
    assert users.count() == before + 1


# Flaky because of order: fails whenever test_register runs before it.
def test_registry_starts_empty():
    assert users.count() == 0


# Flaky because of set ordering: passes or fails depending on PYTHONHASHSEED.
def test_roles():
    assert users.roles() == "admin, editor"


# Flaky: fails for one seed in four, whatever the order.
def test_sometimes_slow():
    seed = current_seed()
    assert seed is None or seed % 4 != 0, "simulated timeout: seed is divisible by 4"


# Failing: never passes.
def test_always_fails():
    pytest.fail("this test fails on purpose")


# Skipped: never runs.
@pytest.mark.skip(reason="needs a network")
def test_needs_network():
    pass