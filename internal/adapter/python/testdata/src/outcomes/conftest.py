import pytest


@pytest.fixture
def broken_setup():
    raise RuntimeError("cannot connect")


@pytest.fixture
def broken_teardown():
    yield
    raise RuntimeError("file is still open")


@pytest.fixture(scope="session")
def database():
    yield "database"
    raise RuntimeError("cannot close the database")