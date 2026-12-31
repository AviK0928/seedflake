"""A tiny module whose tests are flaky on purpose."""

# Shared by every caller, which is what makes one of the tests depend on the
# order it runs in.
_registry = []


def register(name):
    """Add a user."""
    _registry.append(name)


def count():
    """Return how many users are registered."""
    return len(_registry)


def is_adult(age):
    """Return whether someone of the given age is an adult."""
    return age >= 18


def roles():
    """Return the names of the roles, separated by commas.

    The bug: a set has no fixed order. For text, Python picks a new order each
    time it starts.
    """
    return ", ".join({"admin", "editor"})