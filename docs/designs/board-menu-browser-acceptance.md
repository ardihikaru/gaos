# Board card menu: an acceptance script that drives a real browser

Status: Approved at revision 2 and implemented (after review round 1; reports and triage in `docs/designs/reviews/board-menu-browser-acceptance-*-1.md`)

## 1. Problem

The Board tab's card menu (v0.100.0, design `docs/designs/board-card-menu.md`) works by catching
DOM events in the capture phase on the board's host element, before the vendored sisflow library
sees them (`dashboard/static/board.js:684`, `wireMenuHost`). Whether it works depends on the real
library, the real page and a real browser: which listener runs first, which element has focus,
what is hidden by CSS. No automated harness for JavaScript exists in the repository, so the check
is two **manual** register rows, TC-1218 and TC-1219, run by the product owner at release (D-025).

On 2026-12-18, after v0.100.0 was deployed, a script drove Chrome against the live instance and
passed 72 of 72 checks (36 in each colour scheme). That script lives in a session scratch folder.
The project's rule is: when you create, change or delete a test or an automation, update
`pustaka/docs/product/qa-test-plan.html` in the same change, because a test that exists in code
and not in the register is a test nobody knows to run (D-025: the product owner is the runner, and
there is no CI). A check that exists only in a scratch folder is that case. The first version of
that script also showed two defects this design fixes: it skipped, without saying so, the whole
path that opens the menu from the card's button (the board it ran on had no Ready card); and its
"never changes anything" claim rested on one URL pattern.

## 2. The change

One new automation, `deploy/acceptance/board-card-menu-browser.sh`, with its driver
`deploy/acceptance/board-card-menu-browser.mjs`, in the folder that already holds the other
opt-in acceptance script (`deploy/acceptance/live-aim-run.sh`). It signs in to a **running
instance**, opens the Board, and checks that the menu and the interceptions behave as
`docs/designs/board-card-menu.md` says, in the light and the dark colour scheme. It sends no
change to the instance: every non-GET request the browser makes is aborted (2.3).

### 2.1 Files

| File | Change |
|---|---|
| `deploy/acceptance/board-card-menu-browser.sh` | new, mode 755: the wrapper (2.2) |
| `deploy/acceptance/board-card-menu-browser.mjs` | new: the driver (2.3) |
| `deploy/check-stacks.sh` | four assertions on the wrapper, which need no browser (2.5) |
| `pustaka/docs/product/qa-test-plan.html` | rows TC-1225, TC-1226, TC-1227; the scenario prose under a new `<h3 id="sh-board-card-menu-browser">`; one cadence row in the "Who runs these tests, and how often" table (`:58-75`); one sentence in the prose of TC-1218 and TC-1219; the case count in words, twice (`:19`, `:79`); the lede's list of automations (`:19-20`, "across the four deploy automations, the product seed script and ...") gains "the browser acceptance script" |
| `pustaka/docs/assets/toc/product.js` | the case count in words, twice (`:162`, `:168`) |
| `deploy/check-workspace.sh` | the case count in words, in the two `prose_check "QA case count..."` lines (`:133-134`) |
| `README.md` | the registered test cases figure (`:144`) |
| `.claude/rules/qa-test-plan.md` | highest and next TC, the count in words, the Automation map row |

The case count at the time of writing is 1215 ("one thousand two hundred and fifteen"); with three
rows it is **1218** ("one thousand two hundred and eighteen"). The numbers to write are always the
count at the first commit plus 3. No Go file, no dashboard asset, no schema, no event type, no task
status and no docs component changes: the three closed vocabularies (the event catalog BR-05, the
task-status vocabulary, the docs component vocabulary) are not touched. **No release**: nothing a
user sees changes, so no changelog entry and no `product.semver` bump.

The cadence row: automation `deploy/acceptance/board-card-menu-browser.sh`; runner "Product owner";
trigger "Before every release that changes `dashboard/static/board.js` or the vendored board
(`dashboard/static/vendor/sisflow/`), and after the deploy of such a release; never
automatically"; on failure "A failed check is a defect in the Board's card menu: do not release
it; the output names the check". It is opt-in and needs a browser, which is why it is not part of
`go test ./...`.

### 2.2 The wrapper (`board-card-menu-browser.sh`)

Shaped like `live-aim-run.sh`: `set -u`, `cd "$(dirname "$0")/../.."`, the `ok` / `bad` / `info`
printers (`live-aim-run.sh:39-41`), a `mktemp -d` removed by a `trap` on EXIT, INT and TERM
(`live-aim-run.sh:45-54`). **The opt-in gate comes first**, before `mktemp`, as the first thing
after `cd`.

1. **Opt-in.** Without `GAOS_BROWSER_OK=1` it prints `dry run: set GAOS_BROWSER_OK=1 to run it. It
   would:` and four `info` lines (sign in once; open the Board; press keys and click what the menu
   must refuse; send no change) and exits **0**. It runs no `node`, no `npm`, no `curl`, no
   `mktemp` (the pattern of `live-aim-run.sh:58-65`).
2. **Inputs**, all environment variables, checked in this order. A failure prints
   `FAIL <name> is unset or unusable: <why>` and exits 1. **The message never contains the value**,
   only the variable's name:
   1. `GAOS_ACCEPT_URL`: the **dashboard's base URL as the browser reaches it, including the edge's
      prefix**: `https://<host>/app` behind the edge, `http://127.0.0.1:<port>` for a dashboard run
      directly. The dashboard itself has no prefix: `/app` is added by the edge proxy
      (`deploy/STACKS.md:109`; a dashboard run directly serves `POST /auth/login` and
      `/p/{ref}/{section}` at its root, `dashboard/main.go:810`, and `live-aim-run.sh:96` signs in
      at `$BASE/auth/login`). Every path the driver uses is this URL plus a relative path. It must
      match `^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._-]+)?$` or
      `^http://(127\.0\.0\.1|localhost)(:[0-9]{1,5})?$`: no userinfo, query, fragment or trailing
      slash.
   2. `GAOS_ACCEPT_EMAIL`: non-empty, with no whitespace or control character. (The server refuses a
      malformed one itself, `dashboard/auth.go:414-416`.)
   3. `GAOS_ACCEPT_PASSWORD_FILE`: a readable regular file whose mode has no group or other bit:
      `mode & 077 == 0`, with the mode read from `stat -c %a` (GNU) or, failing that, `stat -f %Lp`
      (BSD).
   4. `GAOS_ACCEPT_PRODUCT`: the product's **ref** (id or slug) as it appears in `/p/<ref>/board`.
      Must match `^[A-Za-z0-9_-]+$`.
3. **Tools**, in this order: `GAOS_CHROME` (a path; default the first of `google-chrome`,
   `google-chrome-stable`, `chromium`, `chromium-browser` on `PATH`), else
   `FAIL no Chrome or Chromium (set GAOS_CHROME)`; then `node` of major version 20 or newer, else
   `FAIL node 20 or newer is required`.
4. **Playwright.** If `GAOS_PLAYWRIGHT_DIR` (a directory whose `node_modules/playwright-core` exists)
   is set it is used as is. Otherwise, inside the `mktemp -d` directory `$TMP`: `npm pack
   playwright-core@1.66.0` (a tarball, nothing installed yet); its **sha512 integrity is computed
   with `node` and compared with the constant
   `sha512-VjAtmvoI0E5oNYeas7l4sVNybr2Q0fW67YLQGdXQgYvG4YV2DivtSDRaKnVuJuRYhqE6lBs/Mbq7B0FELupSjA==`**
   (the registry's `dist.integrity` of that version, held in the wrapper); a mismatch prints
   `FAIL playwright-core 1.66.0 does not match its pinned integrity` and exits 1; then
   `npm install --prefix "$TMP" --no-audit --no-fund --ignore-scripts <tarball>`. No browser is
   downloaded (the installed Chrome is driven). A failed `npm` step prints
   `FAIL npm could not fetch playwright-core 1.66.0` and exits 1. `npm` is needed only here and
   nothing is added to the repository, to `dashboard/`, or to the build: the stack rule, "No
   framework, no bundler, no npm" (`.claude/rules/frontend.md:40`), concerns the shipped
   dashboard, which this script does not touch.
5. **Environment for the driver.** The wrapper runs `unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG`
   (a debug variable of Playwright can log request parameters; `NODE_OPTIONS` can preload code next
   to the password), exports `TMPDIR="$TMP"` (so Chrome's profile, which holds the session cookie,
   is under the directory the trap removes), and passes the driver its inputs by environment
   variable: the URL, the email, the **path** of the password file (never its content), the
   product ref, the Chrome path, `GAOS_PLAYWRIGHT_DIR` (set to `$TMP` when it installed there)
   and, if set, the self-test inputs (2.4). It runs
   `node deploy/acceptance/board-card-menu-browser.mjs` and exits with the driver's status.
6. **Optional**: `GAOS_CHROME_NO_SANDBOX=1` adds `--no-sandbox` to Chrome (for a container running
   as root; off by default).

### 2.3 The driver (`board-card-menu-browser.mjs`)

Plain ES module. It loads Playwright with
`createRequire(pathToFileURL(dir + "/"))("playwright-core")`, where `dir` is
`GAOS_PLAYWRIGHT_DIR` (a bare `import` would not find it: Node's ES module resolver ignores
`NODE_PATH` and searches only `node_modules` above the script). The Node built-ins it imports are
`node:fs`, `node:module` and `node:url`. One Chrome, headless, closed in a `finally`.

**Sign-in, once.** `context.request.post(<url>/auth/login, { form: { email, password }, headers:
{ Origin: <origin of url> }, maxRedirects: 0 })`: a call on the context's own request object, so the
cookie it receives is the browser context's. The password is the first line of the file with its
trailing CR and LF removed (an untrimmed newline is refused). Success is **the `gaos_bo` cookie
being present in the context** (`dashboard/handlers_bo.go:25`, the name `live-aim-run.sh:98` also
tests); a status of 400 or more, or no such cookie, prints `FAIL sign-in answered <status>` (with
the response's `Retry-After` in seconds when it carries one; the page's text is not printed) and
exits 2, **without a second attempt**. The server locks an account after 5 failures within 15
minutes for 15 minutes (`dashboard/auth.go:51-53`, answered 422, `:420-422`): one attempt per run
stops a loop, not five runs with a stale password file, which is why the account is dedicated (6).

**It sends no change.** Right after the sign-in, and before any page is opened, the context
installs `context.route("**/*", ...)`: a `GET` or `HEAD` continues; **any other method is aborted**
and recorded (`<METHOD> <path>`). Calls made through `context.request`, such as the sign-in, do not
pass through this route. The driver never activates an **enabled** item of the menu (that would
dispatch or cancel a real card); it activates only a **disabled** one. N13 is the one place that
counts the aborted requests.

**One scheme at a time, and the theme is set, not assumed.** The page reads its theme once, before
first paint: a `gaos_theme` cookie if there is one, else `prefers-color-scheme`
(`dashboard/templates/page.html:36-40`), and `app.js` writes that cookie on every load
(`dashboard/static/app.js:25,808`); `board.js` reads the theme when it mounts. So `emulateMedia` on
a loaded page, or on a context holding the cookie, changes nothing. For each scheme (`light`, then
`dark`) the driver sets the cookie `gaos_theme=<scheme>` on the context (`addCookies`, the URL's
host, path `/`), then **navigates** to `<url>/p/<ref>/board` and waits for `.sfb-card`. Its first
check is T0.

**Reading the board.** The product's id is read from the loaded page, `#board-host[data-product]`
(`dashboard/templates/backoffice.html:527`), not from `GAOS_ACCEPT_PRODUCT`: the document route
takes the id (`GET <url>/products/<id>/board?paged=1`, `dashboard/handlers_board.go:35-45`), and
only the page route accepts a slug. The driver's own reads of the document go through
`page.evaluate(fetch)` and carry the two headers the page sends, `X-Board-State` and
`X-Board-Search`, with the values the page itself used (`dashboard/static/board.js:766-772`), so
the document is the one on screen. A card id on the page that is not in a fresh document is a skip
of that card's check, printed.

**The sample.** The first card in DOM order that has a `⋯` button (`.sfb-card-menu-trigger`) and at
least one move, preferring a card whose status is READY. When there is no card with a menu button
the run prints `FAIL the board has no card with a menu button` and exits 1; when there is such a
card but none has a move, `FAIL no card on this board has a move to test` and exit 1.

**Reset and order.** Within a scheme: T0; P1-P9, P10a, P12, P13 in that order; the sweep P14; then
the page is **navigated again** and N1-N13 run. Each check that opens the menu ends by pressing
Escape and asserting `.gm-menu` is gone. Nothing that opens a sheet or a popover is clicked (N10
below).

**Notice checks have a method.** The board's status line holds a refusal for 8 s and only a new
refusal or the timeout clears it (`dashboard/static/board.js:446,458-468`), so two gestures that
give the same sentence cannot be told apart. Before **every** gesture of N6, N7, N8, N10 and N11
the driver empties `.board-status` (`textContent = ""`), and after it asserts the text is the
expected sentence: `refusals.actions.delete` for Delete and Backspace, `refusals.actions.edit` for
Enter, F2 and a double-click, and `Undo is not available` for Ctrl+Z (the undo sentence is a constant of `board.js`, not part of `refusals.actions`).

Per colour scheme, the checks. The quoted text is what is printed after `ok` or `FAIL`, prefixed
`[light] ` or `[dark] `.

*Theme and document*

| # | Check |
|---|---|
| T0 | `the page is in the <scheme> theme` (`document.documentElement.dataset.theme === <scheme>`) |
| P1 | `the live document carries refusals.targets = ready,working,done,canceled` |

*Positive* (on the sample card unless it says otherwise):

| # | Check |
|---|---|
| P2 | `click on the card's ⋯ opens the GAOS menu, not the library's` (one `.gm-menu`, no `.sfb-menu:not(.gm-menu)`) |
| P3 | `focus is on the menu container, not on an item` |
| P4 | `no Delete / Edit / Duplicate / Move to top|bottom item` |
| P5 | `sample card <id> (<STATUS>): Cancel card enabled iff canceled is in its moves` |
| P6 | `every disabled item of the sample shows a reason` |
| P7 | `the menu has an opaque themed background` (computed `background-color` has alpha 1: `rgb(...)`, or `rgba(...)` with alpha 1) |
| P8 | `ArrowDown moves focus to the first item` |
| P9 | `Escape closes the menu and focus returns to the card` |
| P10a | `right-click opens the same menu` (right-click on the sample: one `.gm-menu`, no library menu) |
| P10b | `a Done card: every item is disabled with a reason` (right-click on the first DONE card; skipped when there is none) |
| P11 | `a Backlog card: Move to Ready is disabled with the scheduler's sentence` (the sentence is the document's `refusals.byStatus` entry for that status and `ready`, `dashboard/board.go:240`; skipped when there is no PENDING card) |
| P12 | `activating a disabled item closes the menu and sends nothing` (on the PENDING card of P11 when there is one, else the first card whose menu has a disabled item; skipped when none has) |
| P13 | `a click outside closes the menu` (the click is on `.board-lede`, `dashboard/templates/backoffice.html:517`, a paragraph with no handler) |
| P14 | the sweep: for each distinct status on the board, **the first card of that status in DOM order, at most 12 statuses**: `<STATUS> card: items enabled iff in moves; each reason is the server's; none is the generic fallback`. The expected enabled state and reason come from a fresh document (`moves`, `trimmed[col]`, else `refusals.byStatus[status][col]`); the generic fallback is the `NO_REASON` of `board.js:504` |
| C1 | once, after both schemes: `the light and the dark menu backgrounds differ` (P7's colours of the two schemes) |

*Negative* (the library's own entry points, E1-E7 of `docs/designs/board-card-menu.md` section 1):

| # | Check |
|---|---|
| N1 | `right-click on a column header opens no library menu` |
| N2 | `right-click on the board body opens no library menu` |
| N3 | `the column ⋯ buttons are hidden` (computed `display: none` on every `[data-menu-trigger="column"]`, at least one) |
| N4 | `the toolbar's undo/redo/export buttons are hidden` |
| N5 | `a click on a column ⋯ (even forced) opens nothing` |
| N6 | `Delete on a card: the card stays, no editor, the refusal notice shows`, and the same for `Backspace` |
| N7 | `Enter on a card: no editor, the edit notice shows`, and the same for `F2` |
| N8 | `F2 on the ⋯ button: no editor, the edit notice shows` and `Delete on the ⋯ button: the card stays, no editor` |
| N9 | `Enter on the ⋯ button opens the GAOS menu and NO editor` |
| N10a | `double-click on a card: no editor, the edit notice shows` (a real double-click on the card's title text) |
| N10b | `a double-click event on a chip inside a card: no editor` (a **bare `dblclick` event**, `new MouseEvent("dblclick", { bubbles: true, cancelable: true })`, dispatched on the sample's first `.tm-chip`, `.cv-chip` or `.repo-chip`: a real click pair would open a sheet or popover, and what is tested is only that the `dblclick` is stopped; skipped when the sample has no chip) |
| N11 | `Ctrl+Z: the undo notice shows` (then Ctrl+Shift+Z and Ctrl+Y, not asserted individually) |
| N12 | `no uncaught page error` (`pageerror`) |
| N13 | `no change was sent: <n> non-GET request(s) aborted` (**FAIL** when `n` is not 0, naming `<METHOD> <path>` of each; this is the check that fails when an interception missed) |

"No editor" is `document.querySelectorAll('.sfb-editor').length === 0`
(`dashboard/static/vendor/sisflow/board/view/editor.js:87`). The notice is the text of
`.board-status` (`dashboard/templates/backoffice.html:526`).

**What must have run, instead of a count.** Checks fall in two lists. **Always run** (they depend
only on the sample, which the run fails without): T0, P1-P10a, P13, N1-N9, N10a, N11, N12, N13. **May be skipped, with a printed `  skip <name>: <why>`**: P10b (no
Done card), P11 (no Backlog card), P12 (no card with a disabled item), P14 for a status whose card
left the board, N10b (no chip). The driver registers the always-run list before it starts and
ends with `FAIL <id> did not run` for any of them that produced neither `ok` nor `FAIL`. C1 runs
when both schemes ran. The summary counts skips.

**Output and exit codes.** One line per check, `  ok   <name>` or `  FAIL <name>` followed, on a
failure only, by `  [<detail>]`. A card is printed by its **id**, never its label, and an id that
does not match `^[A-Za-z0-9._:-]{1,80}$` is printed as `<id>`. Everything printed that came from
the page or the server is passed through a filter that keeps only letters, digits, punctuation,
symbols and ordinary spaces (`\p{L}\p{N}\p{P}\p{S}` and U+0020) and replaces anything else,
including C0 and C1 controls and bidirectional overrides, with `?`, and is cut to 200 characters.
The summary is `<n> checks, <f> failed, <s> skipped`.

| Exit | Meaning | Who |
|---|---|---|
| 0 | every check that ran passed and every always-run check ran | driver |
| 1 | a check failed, or `no card with a menu button`, `no card has a move`, or `<id> did not run` | driver |
| 2 | the sign-in or the setup failed (no `gaos_bo` cookie, Chrome would not start, Playwright would not load) | driver |
| 1 | an input, a tool, the integrity or `npm` failed before the driver started; the message names it | wrapper |
| 0 | the dry run | wrapper |

### 2.4 The self-test

A script that cannot be made to fail proves nothing, so the driver can be shown to fail.
`GAOS_ACCEPT_BOARDJS=<file>` makes it serve that file in place of the instance's `board.js`:
`context.route` on any URL whose **path** ends in `/static/board.js`, whatever its query string
(the page imports it as `static/board.js?v=<fingerprint>`, `dashboard/static/app.js:580-587`),
answered with `fulfill`. It is accepted only when the file is a regular file whose name ends in
`.js`, **and** either `GAOS_ACCEPT_URL` is a loopback origin or `GAOS_ACCEPT_SELFTEST_OK=1` is also
set: the file runs as script in a signed-in session. The file to use is the Board without the card
menu: `git show v0.99.0:dashboard/static/board.js > "$f"` (v0.99.0 is the last release before the
menu). The expected outcome, written in the scenario prose and asserted by the person running it:
exit status **1**, with **P2** and **N13** among the failures (without the menu P2 cannot pass;
with the library's own handlers, Delete on a card sends a request, which the route aborts and N13
reports). No other failure is asserted.

### 2.5 What `check-stacks.sh` asserts about the wrapper (no browser, no network)

Four assertions, in the style of the existing ones, run by a helper that builds, in a `mktemp -d`
directory `$d`, a `bin/` holding symlinks to the real `bash`, `dirname`, `mktemp`, `rm`, `stat`,
`head`, `cat`, `id` and `grep`, and **stub `node`, `npm` and `curl`** that each write a marker file
`$d/ran-<name>` and exit 1. The wrapper is run as
`env -i PATH="$d/bin" "$d/bin/bash" deploy/acceptance/board-card-menu-browser.sh`, so nothing the
wrapper may start is the real one.

1. **Dry run.** No variables. Exit 0, the output contains `dry run`, and **no marker file exists**.
   `ok   the browser script is a dry run without GAOS_BROWSER_OK and starts nothing`; failure
   `FAIL the browser script without GAOS_BROWSER_OK: exit <n>, output '<...>', started: <names>`.
2. **A missing input is named.** `GAOS_BROWSER_OK=1` and the four inputs valid, then each one unset
   in turn: exit 1 and the output contains that variable's name.
   `ok   the browser script names each missing input`; failure
   `FAIL the browser script with <VAR> unset: exit <n>, output '<...>'`.
3. **A password file others can read is refused.** Mode 644: exit 1 and the output contains
   `GAOS_ACCEPT_PASSWORD_FILE`; mode 600 passes that check (the run then ends at the next one: it
   sets `GAOS_CHROME` to a path that does not exist and expects `GAOS_CHROME` in the output).
   `ok   the browser script refuses a password file others can read`; failure
   `FAIL the browser script with a mode 644 password file: exit <n>, output '<...>'`.
4. **It does not carry debug variables or the password into the driver.** The wrapper's source
   contains the line `unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG` and exports `TMPDIR="$TMP"`; and
   it contains no reference to the password file's **content** (no `cat`, `<` redirect or `$(< ...)`
   on `GAOS_ACCEPT_PASSWORD_FILE`).
   `ok   the browser script scrubs the debug variables and never reads the password`; failure
   `FAIL the browser script lacks '<what>'`.

## 3. Phases

**Phase 1, the scripts.** Write the two files and the four assertions. Exit: `bash -n
deploy/acceptance/board-card-menu-browser.sh` is silent; `./deploy/check-stacks.sh` prints the four
new `ok` lines above and `all checks passed`.

**Phase 2, against a running instance.** From the repository root:

```
GAOS_BROWSER_OK=1 GAOS_ACCEPT_URL=https://<host>/app GAOS_ACCEPT_EMAIL=<account> \
GAOS_ACCEPT_PASSWORD_FILE=<file> GAOS_ACCEPT_PRODUCT=<ref> \
  ./deploy/acceptance/board-card-menu-browser.sh
```

Exit: `<n> checks, 0 failed, <s> skipped`, status 0, against an instance that runs v0.100.0 or
later, with the account of section 6. Then the self-test of 2.4 against the same instance: status
1, with P2 and N13 reported as `FAIL`.

**Phase 3, register and counts.** Exit: `cd pustaka && go run . check ./docs`, `cd dashboard && go
test ./...`, `cd pustaka && go test ./...`, `./deploy/check-stacks.sh`, `./deploy/check-workspace.sh`
all pass; `check-workspace.sh` prints `ok   QA register: <n> cases (<r> reserved), highest
TC-<max>` with `<n>` the count at the first commit plus 3 and `<max>` the highest ID at the first
commit plus 3. The Go test count does not change.

## 4. Register

Three new rows after the highest ID in use at the first commit (`TC-1224` at the time of writing,
so `TC-1225`, `TC-1226`, `TC-1227`; at implementation, after PR #150, the highest was `TC-1226` and the rows are `TC-1227`, `TC-1228`, `TC-1229`):

- **TC-1225, positive**, automation `board-card-menu-browser.sh`: the card menu in a real browser
  in both colour schemes (T0, P1-P14, C1).
- **TC-1226, negative**, the same automation: the library's own menus and editor cannot be reached
  and no change is sent (N1-N13), and the self-test fails as 2.4 says.
- **TC-1227, negative**, automation `check-stacks.sh`: the wrapper is opt-in, names a missing
  input, refuses a password file others can read, and scrubs the debug variables (2.5).

The scenario prose quotes the exact `ok` and `FAIL` strings, from the script. **The published page
uses placeholders only** (`<host>`, `<ref>`, `<account>`): no instance name, no product, no
account. The two manual rows **stay**: TC-1218 and TC-1219 cover what the script does not (a card
the design gate holds, a refresh while the menu is open, a 320 px viewport, a label containing
markup, a 200-character label). Their prose gets one sentence naming TC-1225 and TC-1226 as the
automated part. Counts follow the rule's step 3: the case count moves by 3 in every place it
lists; the Go test count does not move.

## 5. Alternatives rejected

| Alternative | Why not |
|---|---|
| Keep the script outside the repository | An unregistered check is one nobody runs (section 1); the first version also skipped its own positive path without saying so |
| A browser test in Go (chromedp) inside `dashboard/` | Adds a dependency to the dashboard module and a browser requirement to `go test ./...`, which today needs neither; a missing Chrome would fail a release gate for the wrong reason |
| Playwright's own test runner with a committed `package.json` and lockfile | A second toolchain in the repository, against the stack rule (`.claude/rules/frontend.md:40`); the opt-in script installs one integrity-pinned package into a temporary directory instead |
| Drive Chrome over the DevTools protocol with `--remote-debugging-port` and Node's built-in `WebSocket`: no package at all | Request interception, input dispatch and focus handling would be hand-written; that is a browser-automation library to maintain, to avoid one pinned, integrity-checked dependency |
| jsdom unit tests of `board.js` | The question is the order of listeners between GAOS's capture handlers and the real library in a real layout engine (focus, `display:none`, `closest`); a simulated DOM answers a different question, and needs npm as well |
| Run it from CI | The project has none, and D-025 makes the product owner the runner for every check |
| Mutate the instance to test the enabled items | A dispatch spends model time and a cancel is final; both are refused by design (non-goals) |

## 6. Security

The script signs in to a real instance with a real account.

- **A dedicated account, and no read-only role exists.** Every signed-in account has the same write
  reach: the gate checks that a session exists and the cookie's MAC, expiry and credential
  fingerprint, and has no role or per-product grant (`dashboard/auth.go:12-14,375,595-667`). "Not
  an auto-fix admin" (`GAOS_AUTOFIX_ADMINS`) limits only unit-defect cards. The account used for
  this script is therefore a full-write production credential, and must be **dedicated to it**,
  added to the instance's users file by the operator for the release check and **removed (or its
  credential changed, which revokes its sessions, `dashboard/auth.go:12-14`) afterwards**. A
  lock-out from five failed runs (2.3) then hits no person. A read-only back-office role would
  remove the exposure; it is **escalated**, not part of this change.
- **The password** is read from a file with no group or other bit by the driver, never put on a
  command line, never put in the environment (only the file's path), never printed, and never part
  of a `FAIL` line. The wrapper scrubs `DEBUG`, `PWDEBUG`, `NODE_OPTIONS` and `NODE_DEBUG`.
- **Transport.** `https://` is required, except for `127.0.0.1` and `localhost`. The driver passes
  no `--ignore-certificate-errors` and sets no `ignoreHTTPSErrors`. The URL's value is never echoed
  in a message, only the variable's name.
- **No change on the server.** Every non-GET, non-HEAD request of the browser is aborted and any
  abort fails N13 (2.3); the sign-in is the one other POST and is not made by the page. The driver
  never activates an enabled item, and its one outside click is on a paragraph with no handler.
- **The session outlives a crash.** The session cookie is valid for 12 hours and logout only
  expires the client's cookie (`dashboard/auth.go:47`, `dashboard/handlers_bo.go:115-118`). The
  browser profile is under `$TMP` (`TMPDIR`), which the wrapper's trap removes, and the browser is
  closed in a `finally`; a `kill -9` of the driver can still leave the profile there until the trap
  runs. The residual risk is accepted and stated: the dedicated account keeps it small.
- **Untrusted data on screen.** Card labels, ids and notices come from the instance. The script
  prints ids and server sentences only, passed through an allow-list filter and cut (2.3), so a
  label cannot write control sequences or bidirectional text to the operator's terminal.
- **The self-test hook** runs a file as script in a signed-in session: it needs a loopback origin or
  a second opt-in, and the file must be a regular `.js` file (2.4).
- **The npm step** is the one new supply-chain surface. The package is fetched as a tarball, its
  sha512 integrity is compared with a constant held in the wrapper before anything is installed, the
  install runs with `--ignore-scripts` into a temporary directory removed on exit, and no browser is
  downloaded. A compromised registry would have to match the pinned integrity.
  `GAOS_PLAYWRIGHT_DIR` lets a person use a package they already trust.
- No new route, no new input to the dashboard, no new origin from the dashboard. The register prose
  uses placeholders only (section 4), so the published page names no instance.

## 7. Risks

- **The checks follow the board's markup** (`.sfb-card`, `[data-menu-trigger]`, `.gm-menu`,
  `.board-status`, `.board-lede`): a rename in `board.js`, the template or the vendored library
  fails the script. That is the intent; `TestTheVendoredBoardHasNoEntryPointTheMenuDoesNotCover`
  (TC-1217) already fails first at the vendoring step.
- **The data on the instance decides what is skipped.** The printed skips and the always-run list
  keep a near-empty board from passing: a board with no card that has a menu button or a move fails.
- **Live refresh during a run** can rebuild the menu under the script. The driver waits for the menu
  and reads the document again where it matters (P14); a flaky run is a finding, not a pass.
- **The pinned integrity must be updated with the version.** A new `playwright-core` version needs
  the new `dist.integrity` in the wrapper; a stale one fails closed, with the message above.

## 8. Non-goals

- No check that activates an enabled item (dispatch, cancel), and so no assertion on what the
  server does with a move.
- No gate-held, refresh-while-open, 320 px or markup-label check: those stay manual (TC-1218,
  TC-1219).
- No CI job, no container image, no browser download, no `package.json` in the repository.
- No change to `board.js`, `app.css`, the server or the vendored library.
- No read-only back-office role (escalated, section 6).
