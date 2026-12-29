# stacks/go/rules

Project-neutral rule texts, one file per area, each with `paths:` frontmatter (only `digest.md` has none and is always loaded). The file table with every file's globs is in [../README.md](../README.md), "Layer globs". House rules live in the project (overlays that append to the copied file, with their own ids); never edit the copy.

**Getting them into a project.** Use `buenzli fetch-rules` (config and how-to: `core/process/rule-delivery.md`, section 5; it adjusts the globs per file with `[overrides]` and adds the globs of your package folders to the code-layer files with `[code] go`; `--init --stack go` writes that list: [../README.md](../README.md), "Package folders"). Without it, copy by hand from the pinned SHA:

1. Copy every `stacks/go/rules/*.md` **except `README.md`** (this guide: it has no `paths:`, so a copy would load in every session) and the chosen `stacks/go/modules/*.md` (see `../modules/README.md`; never its `README.md`) into the project's `.claude/rules/`, each renamed to `go-<file>.md` (root `CLAUDE.md`, "Rule output names").
2. Adjust the `paths:` globs to the project's layout where its packages sit outside the code paths of `../README.md` (a library package outside `internal/` and `pkg/`, for example); never edit rule text.

Step 1, touching only the files copied (house overlays in `.claude/rules/` stay as they are):

```sh
src=<scratch>/agent-buenzli/stacks/go   # the playbook clone at the pinned SHA
mkdir -p .claude/rules
for f in "$src"/rules/*.md "$src"/modules/<module>.md; do   # one modules/ path per chosen module
  name=${f##*/}
  [ "$name" = README.md ] && continue                       # the guides, not rules
  cp "$f" ".claude/rules/go-$name"
done
```

3. Record the SHA in the project's docs; on a pin bump, copy again and diff.

Rule ids (`GO-01`, `GOERR-03`, …) are stable; a project overlay cites them and never reuses one. A project's own rules use the project's own prefix, never a prefix registered in `core/id-prefixes.txt`: the setup check reads a file that carries registered ids as a hand-copied playbook file. An own rule that replaces one of these says so at its end, `*(replaces GO-01)*`; `buenzli refresh` names it when that rule changes ([template](../../../core/templates/rule-file-template.md)). `(policy)` marks a rule that rests on a project decision rather than a doc. Rule-line grammar (`**ID**`, `*prevents*`, the check annotation, the header comment, frontmatter): `core/templates/rule-file-template.md`. `*(check: <tool> X)*` names a check of a stock tool that is on by default (see ../README.md, "Tools"); `*(planned check: staticcheck X via staticcheck.conf)*` names a staticcheck check that is off by default and turned on by the `staticcheck.conf` of ../README.md; `*(planned check: X)*` names one that does not run yet; `*(test: …)*` names the test the project keeps.
