> **Status (2026-11-29):** current — draft v0.1, method from two web apps; Android mapping not yet tried.

# Mockups and parity

Code review and UI tests cannot see a layout. One review of two shipped plans
found dozens of differences between boards and screens. The method below makes the
target clickable and the comparison mechanical.

## 1. Boards and live mockups

| Medium | Use for | Form |
|---|---|---|
| **Board** | new screens, variants side by side, owner review on a canvas | static HTML/image, shares the design system's CSS |
| **Live mockup** | the target of a screen a change touches | rendered **in the real app with the real components**, from deterministic demo data |

### Board process

1. **Classify**: redraw (screen exists), extension (new state/panel/tab, or a
   sibling of an existing screen), new (nothing does this job). Search before
   choosing "new"; most are extensions.
2. **Inventory of shipped controls** (redraw, extension): every control of the
   shipped screen is drawn, explicitly cropped, or marked **removed — owner
   decides**. A removal says whether it is the only route to a function.
3. **Reuse the design system**: each element maps to a catalogued component;
   an element with none is flagged "new component" with why. Colours, sizes,
   spacing come from tokens; a missing token is flagged, not invented.
4. **Owner approval** of the board with its report (kind, inventory,
   component mapping). Designer captions are not UI copy.

### Live mockup order

1. **Baseline**: the mockup reproduces the shipped screen on the demo data;
   parity against the real screen is clean (proves the mockup is faithful).
2. **Target**: change the mockup to what the work should produce; the owner
   clicks it and approves.
3. **Freeze**: per state, a screenshot plus the visible text.
4. **Build**, then **parity** against the frozen target.
5. **After merge**: the approved real shots become the screen's golden
   baseline; the mockup stays as the next baseline or is deleted.

Mockups are committed and compiled (dev/test only), so drift shows up as a
build error or a failed baseline parity. A board for a screen with a live
mockup is marked superseded and points at it.

## 2. Build-target rule

A screen's build target is **its frozen live mockup if it has one, else its
board**. Build exactly what the target shows. Any deviation needs an
owner-signed **product decision id** (the plan's "Changes from the mockups"
table cites it). A plan never drops or changes a target element on its own.

## 3. States and demo data

A **state** is a row in a state registry:

| Field | Meaning |
|---|---|
| id | stable name, file stem (`list-filtered-dark`) |
| screen | mockup and real route/destination |
| dataset | a named deterministic builder (not a snapshot) |
| path | route with placeholders filled from dataset handles |
| actor | a dataset user with a given role |
| prep | UI steps or a domain call after load (open, hover, live update) |
| viewport / scheme | sizes, light/dark |
| selector / mask | text extraction scope; masks for times, ids, counts |

- **Deterministic**: fixed names, times, time zone, locale; a fixed clock in the
  browser or emulator; masks for server-side "now".
- **Same data on both sides**: the mockup is built from the dataset the real
  screen reads, so text diffs show only layout and copy changes. Invented
  mockup data was the main source of parity noise.
- Small, purpose-built datasets per screen family.
- States a mockup cannot show (live collaborative editing, two users) are
  golden-only states of the real screen.

## 4. Parity run

Per state:

1. **Text diff** (the gate): visible-text line sets, after stripping mockup
   chrome and accepted deviations. Every frozen line present, or listed.
2. **Side by side** (the human look): mockup and real screenshot next to each
   other; a person looks at every one.
3. **Image diff** (a hint, never a gate): e.g. RMSE; it ranks what to look at.

Differences are written as **text** (element, property, target value, app
value) so fix agents need no images.

**Verdict file** per run, one line per state, checked by the tool (a state
without a verdict fails):

```text
state                      verdict
list-typical-light         identical
list-filtered-dark         fixed 3f2c1ab
detail-empty               accepted <product decision id>
```

**Approve step** for golden baselines: a `--approve <state>` stores the
current real screenshot and text as the new frozen state, only after the owner
looked at it. Screens shipped without a mockup get regression protection this way.

The tool's exit code means "the tool ran", not "parity passed"; the verdict
file decides.

## 5. Per stack

| Step | Web app | Android (Compose) |
|---|---|---|
| live mockup | dev/test-only route rendering real components from the dataset | `@Preview` functions per state using the real composables and a fake repository fed by the dataset |
| shot | browser test (Playwright or the stack's driver) per state | screenshot tests of the previews (Compose Preview Screenshot Testing, or Paparazzi/Roborazzi) |
| text | `innerText` of the selector | semantics tree text of the root node |
| golden | approved PNG + text, outside or inside git per project rule | the screenshot tool's reference images, updated only by the approve step |

Android architecture: https://developer.android.com/topic/architecture.
Compose previews and screenshot testing:
https://developer.android.com/develop/ui/compose/tooling/previews,
https://developer.android.com/studio/preview/compose-screenshot-testing.
