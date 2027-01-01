---
status: accepted
date: 2027-01-01
decision-makers: owner
category: architecture
accepted-risk: false
---

# YAML files of the user are parsed, with the library of the YAML organization

## Context and Problem Statement

The setup check looks whether a CI workflow runs the rules check and whether a pre-commit hook runs the spec check. It searched the files line by line with patterns of its own for titles, quotes, comments and folded texts. Each form that somebody writes needed one more pattern, and the patterns got in each other's way: the work on 0.17 repaired folded texts and brought a new false alarm with the same change. Should the files be parsed?

## Decision Drivers

* The check says nothing untrue about a file the user wrote, however it is written.
* A dependency needs a reason that the standard library cannot meet (GODEP-07). Go has no YAML parser.
* A file from somebody else's repository must not cost much time or memory.
* The binary stays small and starts fast, since every hook starts it.

## Considered Options

* `go.yaml.in/yaml/v4`
* `github.com/goccy/go-yaml`
* A small reader of our own for the part of YAML that workflows use
* The search by lines, with more patterns

## Decision Outcome

Chosen option: "`go.yaml.in/yaml/v4`", because it is the line the YAML organization develops (v2 and v3 get security fixes only), has no dependencies, needs no newer Go than we do, and bounds nesting and aliases itself.

* `core/go/yamlfile` is the one place that calls it, as `core/go/tomlfile` is for TOML. It takes at most 256 KiB and 100 levels; the largest workflow we have seen has 20 KB. A guard test keeps every other package away from the library.
* The search for a command works on the texts of the decoded file. What stays of the old one is what belongs to the shell: comments, continued lines, `&&` and `;`.
* A file that is no valid YAML is unknown, so nothing is offered because of it.
* `buenzli refresh` still reads the lines of a workflow, since it quotes those that the user has to edit. The front matter of our docs is a format of its own and stays with its reader.

### Consequences

* Good, because titles, quotes, folded texts, anchors and lists need no code of ours.
* Good, because a hook of pre-commit or lefthook is told from one that runs at another time.
* Bad, because the binary grows by 0.5 MB (7 percent).
* Bad, because there is one more library to keep up to date; `govulncheck` in the gate reports what is known to be unsafe in it.

### Confirmation

Tests in `core/go/yamlfile/` (hostile texts end soon and with an error) and `core/go/setup/` (the cases of the old search and those it got wrong), and the guard in `core/go/guards/`.

## Pros and Cons of the Options

### `github.com/goccy/go-yaml`

* Good, because it is a parser too, so it would end the patterns as well.
* Bad, because its last release is a year old (v1.19.2, 2026-01-08), that of the chosen one two months.

### A small reader of our own

* Good, because there is no dependency.
* Bad, because it is what we had, and it was wrong again and again.

### More patterns

* Good, because the change is small.
* Bad, because the next form of writing brings the next fault.

## More Information

Revisit if: the library is no longer maintained, or the binary must get smaller.
