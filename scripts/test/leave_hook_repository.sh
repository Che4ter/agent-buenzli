# Sourced by every shell test before anything else. In a git hook these variables name the user's repository; the
# tests run git in temporary ones. The two that only carry `-c` settings stay, as in scripts/git_env.py.
# shellcheck disable=SC2046 # reason: one word per variable name
unset $(git rev-parse --local-env-vars | grep -v -x -e GIT_CONFIG_PARAMETERS -e GIT_CONFIG_COUNT)
