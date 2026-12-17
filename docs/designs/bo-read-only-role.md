# Back office: a read-only account

Status: Approved at revision 2 (after review round 1; reports and triage in `docs/designs/reviews/bo-read-only-role-*-1.md`)

## 1. Problem

Every back-office account has the same reach. The gate checks that a session exists (a verified
MAC, an expiry in the future, an account that still exists, a credential fingerprint that still
matches) and nothing else (`gateServe`, `dashboard/auth.go:595-645`). This is a recorded decision:
the back office has no roles, every account that can sign in can do everything (D-079,
`pustaka/docs/product/decision-log.html`; BRD "Authentication", `pustaka/docs/product/brd.html:157,187`;
open question OQ-37, `pustaka/docs/product/open-questions.html:913-922`).

That is a problem for one kind of account: one that exists only to *look*. The browser acceptance
script (`deploy/acceptance/board-card-menu-browser.sh`, design
`docs/designs/board-menu-browser-acceptance.md` section 6) signs in to the live back office to open
the Board. Whatever account it uses, its password file and its 12-hour session cookie are a
**production write credential**: whoever reads either can dispatch and cancel cards on every
product. The script's own network guard (it aborts every request that is not a GET or HEAD) protects
against the script, not against a stolen credential. That design files the missing role as an
escalation; this is that role.

**Scope, stated narrowly.** This change gives an account the ability to be *unable to write*. It is
the answer to the automation case. It is not the answer to "an auditor or stakeholder may watch":
D-028 puts "read-only external credentials" for an external auditor out of the core product, and
nothing here changes that. It is also only part of OQ-37, which asks about label and contact
rights per role; those stay open.

## 2. The change

An account in the users file can be marked **read-only**. A read-only session may read everything
any session reads; every request it makes with a method other than GET, HEAD or OPTIONS to a
back-office route is refused with 403 before any handler runs, with one named exemption (2.3).
Nothing else about accounts changes: sign-in, the lockout, the session lifetime, the cookie, the
same-origin check and the bearer routes are as they were.

### 2.1 Files

| File | Change |
|---|---|
| `dashboard/auth.go` | `account` gains `readOnly bool`; `parseUsers` reads the optional suffix (2.2) and keeps the most restrictive role for a repeated address; the fingerprint of a read-only account covers the role; `session` gains `ReadOnly`; `sessionFrom` fills it from the account; `gateServe` refuses a read-only session's unsafe method (2.3); constants `msgReadOnly`, `readOnlyMayPost` |
| `dashboard/auth_readonly_test.go` | new: four Go tests (2.5) |
| `dashboard/main.go` (or `auth.go`) | one startup log line: how many read-only accounts there are and how many of them are also listed as auto-fix admins (a count, never an address) |
| `pustaka/docs/guide/bo-sign-in.html` | the users-file format with the suffix; "edit the existing line, never append a second one for the same address"; what a read-only account can read; the account-creation recipe (2.4); "do not list a read-only address in the auto-fix admins file" |
| `pustaka/docs/product/decision-log.html` | **D-141**, the decision (2.7), and the entry count "One hundred and thirty-nine entries" → "One hundred and forty entries" |
| `pustaka/docs/product/brd.html` | `:157` and `:187`: "it has no roles" gains "except a read-only account (D-141)" |
| `pustaka/docs/product/open-questions.html` | OQ-37 (`:913-922`): one sentence that D-141 answers the read-only part; the question stays open for label and contact rights |
| `pustaka/docs/product/qa-test-plan.html` | rows TC-1230 to TC-1233; their prose under a new `<h3 id="go-bo-read-only">`; `:69` and the browser-script prose at `:5492`, whose wording "the back office has no read-only role" becomes "use a read-only account"; the case count in words (2.1.1) |
| `pustaka/docs/assets/toc/product.js` | the case count in words, twice (`:162`, `:168`); the Go test count in words (`:168`) |
| `pustaka/docs/assets/toc.js` | `semver: "0.100.4"` → `"0.101.0"` (`:22`) |
| `pustaka/docs/changelog.html` | v0.101.0 |
| `deploy/check-workspace.sh` | `:133-134` case count; `:118,122` Go test count; `:135` decision count |
| `README.md` | `:12` Product version; `:142` Go tests (`1061 … 1036 in dashboard/`); `:144` registered cases |
| `.claude/rules/qa-test-plan.md` | highest and next free TC, the count in words, the Automation map row for `dashboard (go test)` |
| `deploy/acceptance/board-card-menu-browser.sh` | header lines 14-16 only: use a read-only account, no longer "dedicated because no such role exists". No logic change |

No new event type, task status or docs component: the three closed vocabularies are untouched. No
schema statement. No new environment variable and no new file or mount: the role lives in the users
file the dashboard already reads (`GAOS_BO_USERS_FILE`, `dashboard/auth.go:275-281`), so
`deploy/stacks/compose.prod.yaml` does not change.

#### 2.1.1 The values, at the first commit of the implementation

Re-read each at the first commit; they move when another change merges first.

| What | Now | New | Where |
|---|---|---|---|
| Highest TC; next | TC-1229; TC-1230 | rows TC-1230, TC-1231, TC-1232, TC-1233 | `qa-test-plan.html`, `.claude/rules/qa-test-plan.md` |
| Cases | 1220 ("one thousand two hundred and twenty") | 1224 ("one thousand two hundred and twenty-four") | `qa-test-plan.html:19,80`; `product.js:162,168`; `check-workspace.sh:133-134`; `README.md:144` |
| Go tests | 1061 ("one thousand and sixty-one"); `dashboard/` 1036 | 1065 ("one thousand and sixty-five"); 1040 | `product.js:168`; `check-workspace.sh:118,122`; `README.md:142` |
| Decision entries | 139 | 140 | `decision-log.html`; `check-workspace.sh:135` |
| `semver` | 0.100.4 | 0.101.0 | `toc.js:22`; `README.md:12` |

The four tests map to the four rows: TC-1230 `TestTheUsersFileRoleSuffix` (positive and negative),
TC-1231 `TestAReadOnlySessionCannotWrite` (negative), TC-1232
`TestAReadOnlyAccountCanSignInAndOut` (positive), TC-1233 `TestAReadOnlyAddressInTheAdminListIsCounted`
(negative).

### 2.2 The users-file format

A line is `address:hash`, where the hash is `pbkdf2-sha256$<iter>$<salt>$<hash>`
(`dashboard/auth.go:168-199`). The new form is

```
address:hash:read-only
```

- `parseUsers` already splits a line at its first `:` into the address and the rest. The new rule
  splits the rest at its first `:` into the hash text and a suffix. The hash text is
  `$`-separated base64 without padding, which contains no `:`, so the split is unambiguous. No `:`
  in the rest means no suffix.
- After the existing whole-line trim, the suffix is **exactly** `read-only`. The characters after
  the second `:` are compared without additional trimming. `:readonly`, `:read-only:x`, `:admin`,
  an empty suffix, `:READ-ONLY`, and whitespace adjacent to that separator make the
  **line skipped**, logged as
  `auth: users file line %d: unknown role suffix (skipped)`: by number, never by content, like a
  malformed hash. A skipped line means the account does not exist; the failure is closed.
  (The line as a whole is still trimmed once at its two ends, as today, `auth.go:174`.)
- **A repeated address: the most restrictive role wins.** Today the first line for an address wins
  and later ones are logged as duplicates (`auth.go:194-197`). The first line still supplies the
  hash. But if **any** accepted line for the address carries `:read-only`, the account is
  read-only. An operator who "appends" a read-only line below an existing full line gets a
  read-only account, not a silent no-op. The guide still says to edit the line.
- **The fingerprint** (`account.fp`, the first 16 hex characters of the SHA-256, `auth.go:156`)
  stays the SHA-256 of the hash text **for an account that is not read-only**, so no existing
  session is invalidated by this release. For a read-only account it is the SHA-256 of
  `<hash text>:read-only`. Marking an account, or unmarking it, therefore changes its fingerprint
  and **signs out every session it has**: a cookie captured while the account was read-only does
  not become a write cookie when the mark is removed.
- The role is read from the loaded accounts at each request (2.3), so it applies from the next
  restart of the dashboard; the file is read once at start.
- A binary older than this change reads the same file and fails closed: `…hash:read-only` is not
  valid base64, so the line is skipped and the account cannot sign in.

### 2.3 The gate

In `gateServe`, in the `classBackOffice` branch, after the session is verified and stored on the
request (`dashboard/auth.go:641`), before `mux.ServeHTTP`:

```go
if ss.ReadOnly && !safeMethod(r.Method) && !readOnlyMayPost[pat] {
    s.refuseReadOnly(w, r)   // 403
    return
}
```

- `safeMethod` is GET, HEAD, OPTIONS: the set `crossOriginOK` uses (`auth.go:652`). One function,
  used by both.
- `msgReadOnly` = `this account is read-only`. A constant, so a test quotes it.
- `refuseReadOnly` answers **403 in both cases**. For a plain request the body is JSON,
  `{"error":"this account is read-only"}`. For an htmx request (`HX-Request` is set) it renders the
  existing toast (`v.Toast = msgReadOnly`, `RenderWithChrome("empty")`, the shape of `s.toast`,
  `dashboard/handlers_cw.go:188-193`) with status 403, because the page swaps any 2xx-4xx body
  (`dashboard/templates/page.html:16`) and raw JSON would otherwise land in `#sink`. It is not the
  sign-in sheet: the person is signed in.
- **One exemption, by name.** `readOnlyMayPost` = `{"POST /ui/notices/seen": true}`, with its reason
  in a comment: the Notifications page posts it by itself on load and on visibility change
  (`dashboard/templates/bell.html:34-35`) and the handler changes no server state, only the
  browser's own read mark (`dashboard/bell_view.go:94-114`). Without it a read-only person would
  get a refusal on every view of that page. The non-GET back-office routes were read for others of
  this kind: `POST /ui/cw/step/{n}` renders the next step of the create-workflow wizard and its
  last step plans a workflow (it starts model work), so it is refused; `POST
  /integrations/ai-profiles/{id}/test` makes an outbound call, so it is refused. A new exemption is
  a deliberate edit of one map, and test 2 holds the map to exactly this one entry.
- It is a **method** rule, not a route list: one rule covers every back-office route that exists
  now and every one added later. A write added as a GET would escape it. The guard for that already
  exists: `readOnlyGET` and `TestEveryRouteIsClassified` (`dashboard/auth_test.go:259-299,324-406`)
  fail when a registered back-office GET pattern is not on the reviewed list, each entry with a
  written reason.
- **Not affected**, because the gate gives them another class: the public routes (`publicPatterns`,
  `dashboard/auth.go:516-531`: sign-in and sign-out, the merge-confirmation pages whose credential
  is their own token, the tokenized read-only view and its timeline, the health route) and the
  bearer routes. A read-only account can therefore sign out.
- The 403 is written by the gate, so the handler never runs: no state, no event, no outbound call.

### 2.4 Creating the account (an operation; the recipe also goes into the sign-in guide)

On the instance's host, after the release is deployed (the binary must know the suffix first, else
the line is skipped). `<users file>` is `deploy/stacks/prod.bo-users` in the host's checkout (the
bind mount of `compose.prod.yaml:269`); `<address>` is the account's address; none of them is a
tracked name.

1. **The password.** On the operator's machine, in a subshell with `umask 077`: 24 random bytes,
   `base64`, with `=+/` removed (about 30 characters), written to `~/.gaos/<account>.password`, mode
   600.
2. **The host copy.** Over ssh **standard input**, never an argument:
   `ssh <host> 'umask 077; cat > ~/.gaos/<account>.password' < ~/.gaos/<account>.password`. Whether
   the host keeps this copy is the operator's choice (the script runs from a workstation, so it is
   not needed there); when the operator asks for it, it stays, mode 600, and is the only copy of the
   plaintext on the host.
3. **The hash, never shown.** On the host: `docker run --rm -i --entrypoint /dashboard
   <dashboard image> hash-password < ~/.gaos/<account>.password` with its output captured in a
   shell variable and written straight into step 4; it is not printed.
4. **The line.** Back up the users file **outside** `deploy/stacks/` (so the deploy script's
   `*.bo-*` symlinking does not pick it up), mode 600: `cp -p` to `~/.gaos/bo-users.bak-<date>`.
   Ensure the file ends in a newline (append one if it does not: a last line without one would be
   glued to the new one and, under 2.2, skipped, taking an operator account with it). Then append
   `<address>:<hash>:read-only` **in place** (`>>`; the file is a bind mount, and a rename would
   leave the container with the old inode).
5. **Restart** the dashboard container (`docker restart gaos-prod-dashboard-1`, as the reset recipe
   in the sign-in guide does).
6. **Verify**, in this order: (a) an **existing** operator account still signs in; (b) the new
   account signs in; (c) `GET` of the Board answers 200; (d) a `PUT` of a card move answers 403 with
   `this account is read-only` **and the card is unchanged** (read the card's status before and
   after); (e) a second sign-in is not needed for any of it.

No account was ever created for the browser script before this change: its runs so far used an
operator's own account, so there is no earlier dedicated full-write account to retire. After this
change the script's documentation points at the read-only account, and the operator's own account
stays out of the script.

**Lifetime.** The account is **permanent but read-only**: it can read everything an operator can
(section 5) and write nothing. To rotate or remove it, edit its line (changing the line changes
its fingerprint, so its sessions end) and restart.

### 2.5 Tests (`dashboard/auth_readonly_test.go`, Go)

1. `TestTheUsersFileRoleSuffix` (positive and negative): `a@x:HASH:read-only` is a read-only
   account; `b@x:HASH` is not; each of `:readonly`, `:read-only:x`, `:admin`, `:`, `:READ-ONLY`,
   `HASH :read-only`, `HASH:read-only ` (trailing space inside the line is trimmed at the line's end,
   so this one is read-only; the test says so) behaves as 2.2 says; **a full line followed by a
   read-only line for the same address gives a read-only account** (and the reverse order too); the
   skipped-line report quotes no content; the fingerprint of a plain account is equal to the one
   computed before this change (a fixed fixture, so no session is invalidated), and the fingerprint
   of the same hash read-only differs.
2. `TestAReadOnlySessionCannotWrite` (negative): a server built with `newTestServer`-style helpers
   and two accounts, one read-only. For **every pattern in `s.patterns` that is a back-office
   non-GET** (not in `publicPatterns`, not bearer), the path being the pattern with each `{x}` filled
   with `x`: the read-only session gets 403 whose body quotes `msgReadOnly` **except** the one
   pattern in `readOnlyMayPost`, which gets a status that is not 403; the same with `HX-Request`
   set (403, body contains `msgReadOnly` as text). `readOnlyMayPost` equals exactly
   `{"POST /ui/notices/seen"}`. The normal session on the same requests never gets a body that quotes
   `msgReadOnly`. This runs over the real route table (the loop of
   `dashboard/auth_test.go:361-400` is the model), not stubs.
3. `TestAReadOnlyAccountCanSignInAndOut` (positive): the read-only account signs in (200) and
   `POST /auth/logout` answers 200; `HEAD` and `OPTIONS` to a back-office route are not refused by
   the gate; `GET /v1/products` with the read-only cookie and no bearer answers 401, as for any
   caller without a bearer.
4. `TestAReadOnlyAddressInTheAdminListIsCounted` (negative): the helper behind the startup line
   returns `(readOnly, readOnlyAlsoAdmin)`; with a users file of two read-only accounts and an
   admin file naming one of them it returns `(2, 1)`, and the line it builds contains no address.

Mutation checks at implementation: removing the gate line fails test 2; accepting any suffix fails
test 1; making the first line win for the role fails test 1's repeated-address case; computing the
fingerprint without the role fails test 1; emptying `readOnlyMayPost` fails test 2.

### 2.6 The acceptance script

No logic change. Its header and the register prose say: use a read-only account. Its own guard
(aborting every request that is not a GET or HEAD) stays: the two protections are independent, and
the script must also work against a build that has no role.

### 2.7 D-141

`pustaka/docs/product/decision-log.html`: "A back-office account may be marked read-only, in the
users file, and is then refused every request that is not a GET, HEAD or OPTIONS."
Context: D-079 (no roles), OQ-37, D-028. Decision: the role is a per-account mark on its line, an
exact suffix, a method rule in the gate, one named exemption for a read mark that is a cookie; it
answers the automation case and **not** the external-auditor case of D-028, and not OQ-37's label
and contact rights. Consequences: a read-only account reads everything an operator reads; a role
change signs the account out; a repeated address keeps the most restrictive role.

## 3. Phases

**Phase 1, the code, the tests, the registers, the release.** One pull request. Edit `auth.go`, write
the four tests, then every row of 2.1 and the values of 2.1.1. Exit: `cd dashboard && go test ./...`;
the five mutations of 2.5 each fail the test named; `cd pustaka && go run . check ./docs`; `cd
pustaka && go test ./...`; `./deploy/check-stacks.sh`; `./deploy/check-workspace.sh` all pass, and
`check-workspace.sh` prints `QA register: 1224 cases (9 reserved), highest TC-1233` and `Go test
count: 1065`.

**Phase 2, merge, tag, deploy.** Merge from the main checkout, tag `v0.101.0`, deploy with
`deploy/rebuild-restart.sh prod deploy --tag v0.101.0` (umask 022). This is also the first deploy
that runs the post-deploy probes as changed in v0.100.2 (`probe()`, `deploy/rebuild-restart.sh`),
so its log is read for any `FAIL`. Exit: the containers are healthy; the script's probes
(`/api/healthz`, `/`, `/app`, `/docs`, `/app/`) report ok; `/app/healthz` answers 200; the number of
environment keys of the dashboard container (`docker inspect gaos-prod-dashboard-1`, count of
`Config.Env` entries) equals its count before the deploy.

**Phase 3, the account (2.4).** Exit: the verification of 2.4 step 6 passes, and
`board-card-menu-browser.sh`, run with the new account against the instance, ends `0 failed`.

**An operator action, outside this design**: telling the operator, by the instance's WhatsApp
notifier, that the role is live. The message names the release and the account's address, says
where the password file is **on the operator's machine** only, and carries no password, hash, key,
host address or host path.

## 4. Alternatives rejected

| Alternative | Why not |
|---|---|
| A separate file of read-only addresses (like `GAOS_AUTOFIX_ADMINS`, `dashboard/handlers_autofix.go:19`) | A new variable and a new secret mount in `compose.prod.yaml`; a bind mount whose source is missing is created by Docker as a directory; and two files to keep in step. The role belongs to the account, so it is on the account's line |
| The role in the session cookie | The cookie is MAC-signed and could carry it, but then the role could not change until the person signs in again. Reading it from the account at each request, with the role in the fingerprint, gives both: a change takes effect and ends the old sessions |
| The role not in the fingerprint | A cookie stolen from a read-only account would become a write cookie the moment the mark is removed (security review SEC-4) |
| A naming convention (`ro-…@…` is read-only) | Implicit, invisible in the file, and the role would follow a name, not a decision |
| Per-route permissions or per-product grants | A role system for a need that is one question: may this account write? The method rule answers it in one place; grants are a separate, larger design |
| The first line for an address wins, as today | An appended read-only line would be a silent no-op and leave a full-write account (security review SEC-1) |
| Keep using a full-write account for the script | The exposure section 1 names stays |
| Hide the write controls from a read-only person | The server is the authority and is the part that makes the credential safe; the screen change is a follow-up (non-goal) |

## 5. Security

- **What a read-only account can read.** The same pages and streams as any account: the Board,
  conversations, policies, traffic, the PR and auto-fix views, and the model-written text they show.
  It is *read-only*, not *low-privilege*. The role removes the ability to change the system; it does
  not narrow what is visible, and the sign-in guide says so. A permanent read-only account on the
  host is therefore a permanent read credential, which is why it has its own password, is not an
  operator's, and can be removed by editing one line.
- **What it cannot do.** Any non-GET/HEAD/OPTIONS request to a back-office route other than the one
  exemption: moves, cancels, planning, linking repositories, answering questions, AI profile and
  policy edits, sealed-secret writes, auto-fix configuration, notices.
- **Fail closed.** A line with an unknown suffix is skipped; an old binary skips the new form; a
  repeated address keeps the most restrictive role; a role change ends the account's sessions.
- **GET routes that change state.** The reviewed list is `readOnlyGET` (38 back-office GET
  patterns, each with a reason; the gate never sees the 8 public ones and the 8 bearer ones are a
  different class), enforced by `TestEveryRouteIsClassified` against the running route table, not
  the source text.
- **Public POST routes** (`/m/look`, `/m/act`) take their own token; a session does not matter to
  them.
- **Session and password.** Unchanged: PBKDF2, the 5-failures-in-15-minutes lockout
  (`auth.go:51-53`), 12-hour sessions, the same-origin check. The lockout is per account, so a
  failing script run locks only the script's own account. The password is random (24 bytes, about
  30 characters), held in a mode-600 file on the operator's machine and, when the operator asks for
  it, on the host; never an argument, never printed; the hash goes only into the users file, whose
  backup is outside `deploy/stacks/`, mode 600.
- **A read-only address that is also an auto-fix admin** gets the admin *rendering* of read views
  (for example the contact destinations), though every write is still refused. The startup line
  counts such accounts, and the guide says not to list one; a code precedence would touch the
  twenty call sites of `autoFixAdmin(email)` for a case that is an operator mistake.
- Nothing new is exposed: no route, no input to the dashboard, no outbound call, no origin.

## 6. Risks

1. **A future write added as a GET** would be open to a read-only session. The existing
   `TestEveryRouteIsClassified` fails when the back-office GET list changes without a reviewed
   entry; the rule that a feature-sized change starts as a design is `docs/rules/gaos-design-review.md`.
2. **The role applies at the next restart**, because the users file is read once at start. That is
   the existing behaviour for any account change.
3. **The Board still shows its write controls to a read-only person.** A click is answered 403. The
   Board's own code keeps a server's reason only for 409 (`dashboard/static/board.js:801-803,847-851`),
   so the Board shows a generic save failure for a 403, not `this account is read-only`. Acceptable
   for an automation account; awkward for a human; see non-goals.
4. **The users file is edited by hand.** The steps of 2.4 (a trailing newline, a backup outside
   `deploy/stacks/`, the check that an operator account still signs in) exist because a wrong edit
   can lock every person out of production.

## 7. Non-goals

- No other role, no admin tier, no per-product grant, no change to `GAOS_AUTOFIX_ADMINS`, and not
  the label and contact rights of OQ-37.
- No external auditor credential (D-028).
- No hiding or disabling of write controls in the UI, and no reading of a 403's reason in
  `board.js`, for a read-only account.
- No management screen for accounts: the users file stays the only place.
- No change to the bearer API, the public routes, or `pustaka`'s own sign-in.
- No change to the browser script's logic.
