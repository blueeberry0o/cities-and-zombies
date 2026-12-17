import os

import pytest


def pytest_configure(config):
    config.addinivalue_line(
        "markers", "slow: slow tests (full-res CPU forward) — enable with ML_SLOW_TESTS=1"
    )


def pytest_collection_modifyitems(items):
    for item in items:
        if "slow" in item.keywords and os.environ.get("ML_SLOW_TESTS") != "1":
            item.add_marker(pytest.mark.skip(reason="set ML_SLOW_TESTS=1 to run"))
