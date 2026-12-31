import threading

import pytest


def test_quick():
    pass


def test_hangs():
    threading.Event().wait()


@pytest.fixture
def hangs_later():
    yield
    threading.Event().wait()


def test_hangs_in_teardown(hangs_later):
    pass