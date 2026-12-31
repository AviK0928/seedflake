import unittest

import pytest


def test_pass():
    pass


def test_fail():
    assert 1 + 1 == 3


def test_skip():
    pytest.skip("not today")


@pytest.mark.parametrize("text", ["good", "bad", "a::b"])
def test_text(text):
    assert text != "bad"


def test_setup_error(broken_setup):
    pass


def test_teardown_error(broken_teardown):
    pass


# Always passes. The shared fixture fails later, and not because of this test.
def test_database(database):
    assert database


@pytest.mark.xfail(reason="bug 12")
def test_xfail():
    assert False


@pytest.mark.xfail(reason="bug 12")
def test_xfail_passes():
    pass


@pytest.mark.xfail(reason="bug 12", strict=True)
def test_xfail_strict_passes():
    pass


@pytest.mark.xfail(reason="crashes", run=False)
def test_xfail_not_run():
    pass


class TestCart(unittest.TestCase):
    def test_total(self):
        self.assertEqual(1, 2)