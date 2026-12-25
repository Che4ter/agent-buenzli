# Security policy

## Reporting a vulnerability

Report a vulnerability privately through GitHub's private vulnerability reporting of the
public repository: **Security** tab, **Report a vulnerability**
(https://github.com/Che4ter/agent-buenzli/security/advisories/new). Please do not open a
public issue for it.

This repository holds rules, checks, scripts and hooks that run inside other people's
projects (the Credo checks, the Claude Code plugin hooks, `buenzli fetch-rules` (the Go binary), the
`mix buenzli.*` tasks). Reports about those are in scope: for example a path or command
injection, a write outside the project root, or a hook that exposes data it should not.

## What to expect

The maintainer reads reports as time allows and answers through the advisory. There is no
service-level promise; this is a small project. A fix lands in the next export and is
recorded in the root `CHANGELOG.md`, under the area of the change.

## Supported versions

Only the latest commit of `main` is supported. Consumers pin a commit or tag and update on
their own schedule.
