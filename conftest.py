"""Shared pytest setup: no test reads the user's git configuration or works on the user's repository.

A global `commit.gpgsign = true` makes every `git commit` in a temporary repo
ask for a passphrase. Every test process (and each child git) sees an empty
global config and no system config; a test that needs an identity sets it on
its own repo or command line. The variables a git hook sets go first, else a
git call in a temporary repo would work on the repository of the hook.
"""

import os

import git_env
import pytest

git_env.leave_hook_repository()


@pytest.fixture(autouse=True)
def _isolate_git_config(monkeypatch):
    monkeypatch.setenv("GIT_CONFIG_GLOBAL", os.devnull)
    monkeypatch.setenv("GIT_CONFIG_NOSYSTEM", "1")
