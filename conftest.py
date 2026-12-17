"""Shared pytest setup: no test reads the user's git configuration.

A global `commit.gpgsign = true` makes every `git commit` in a temporary repo
ask for a passphrase. Every test process (and each child git) sees an empty
global config and no system config; a test that needs an identity sets it on
its own repo or command line.
"""

import os

import pytest


@pytest.fixture(autouse=True)
def _isolate_git_config(monkeypatch):
    monkeypatch.setenv("GIT_CONFIG_GLOBAL", os.devnull)
    monkeypatch.setenv("GIT_CONFIG_NOSYSTEM", "1")
