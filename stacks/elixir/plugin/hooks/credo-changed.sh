#!/bin/sh
# PostToolUse hook for Edit|Write|MultiEdit on .ex/.exs files: see credo_changed.py.
# Advisory output on stdout (exit 0), blocking checks on stderr (exit 2); the
# Python side fails open (exit 0) on any error.
exec python3 -I "$(dirname "$0")/credo_changed.py"
