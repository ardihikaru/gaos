# A merged pull request moves its task to "merged"

**Status:** Approved (rev 5, after round 4; approved by the operator 2026-12-04, both risks of §12 (1)–(2) accepted)
**Decision:** D-132 (recorded with the implementation)
**Version:** v0.89.0
**Author:** the elephant (one session). **Reviewers:** the five `gaos-goldfish-*` lenses.

The security lens applies (`docs/rules/gaos-design-review.md`, "The security criterion"): the change adds
a public page, a one-time token, and a contract method that writes to an outside system on a named
person's behalf.

**Operator rulings.** (a)–(d) are from 2026-12-04, before review (§1). (e) and (f) were given after round 3:

- **(e)** A task with several pull requests is written once, after the last open one has closed or merged.
- **(f)** The confirmation link may travel over a public-http WhatsApp gateway only by opt-in, as with
  D-131. With the opt-in on, the link crosses that network in clear. Anyone who reads it there can make the
  development-done write on the developer's behalf. This is an accepted risk (§12, risk 1).

**Success.** A review pull request merges on a GitHub repository of a product bound to a task tracker, and
its body names a task code. GAOS freezes the code at the merge. Once no open pull request names that task,
GAOS makes one `RecordMerge` call for that wait and tells the carrier's author the outcome. The carrier is
the newest merged row of the wait. There is at most one live confirmation link per task and person. The
outcome is one of four:

- **merged:** the tracker records the task as merged, or the task was already further along. The author is
  told.
- **confirm:** the task is still in development. The author's own WhatsApp number gets a one-time link.
  - **Accept** asks the tracker to mark the task development-done on the author's behalf, then merged.
  - **Reject** changes nothing.
- **not changed:** the author is told why. The reasons are: the tracker refused; the code is unknown; nobody
  decided within 24 hours of the task becoming ready; the link could not be delivered.
- **silent:** nothing is sent, because one of these holds:
  - no tracker is bound, or this instance has no usable connection;
  - the author was already told, while the pull request was open, that the code is unknown;
  - the tracker's answer could not be read (D-118 (1));
  - the row is covered by another row of the same wait (`grouped`).

A merge notice never goes to a WhatsApp group.

## 0. Terms

- **Task tracker, tracker.** A system that implements GAOS's published contract
  `gaos.tasktracker.v1.TaskTracker` (`pustaka/docs/downloads/task-tracker-v1.proto:15-21`), bound to a
  product (D-118, `docs/designs/task-tracker-contract.md`). **The reference tracker** is the operator's own
  implementation. It lives outside this repository, and D-118 keeps its name and internals out.
- **Task code.** The code that a pull request names on its template line `Kode (jika dari task manager):`.
  `extractTaskCode` reads it (`dashboard/prtemplate.go:49`), and `ApplyBundleLinks` stores it as
  `PullRequest.TaskCode` (`dashboard/bundles.go:73-104`). Examples use invented codes such as
  `SHOP-FEATURE-00042`.
- **Merge code.** The task code frozen on the row at the merge, `PullRequest.MergeCode` (§4.1).
  - A later body edit, or a re-sync, changes `TaskCode` but never `MergeCode`. A re-sync calls
    `ApplyBundleLinks` on a final row (`fixprpoll.go:570-573`).
  - The write-back reads only `MergeCode`.
- **Sibling.** Another review row of the same product whose `TaskCode == code` or whose `BundleKey ==
  "task:"+code`.
  - Both tests are needed. A planned bundle keeps its key when the code changes (`bundles.go:99-102`), and a
    linked row without a code adopts its linker's key (`bundles.go:134-139`).
- **Wait.** The pending rows of one `(product, MergeCode)`. A wait is ready once no sibling is open or draft
  inside the poll window. Its **ready time** is the newest `FinalAt` among its rows and those siblings.
- **Carrier.** The row of a wait with the greatest `FinalAt`, ties broken by the smallest `Key`. It holds the
  wait's write-back state.
  - When the carrier leaves `pending`, the wait's other rows become `grouped`, which is terminal and silent.
  - A task whose pull requests merge in separate waits has one carrier per wait.
- **Work states.** Contract terms that every tracker maps its own states onto (§3.2):
  - **in development:** started, and not yet declared finished;
  - **development-done:** declared finished, including any later review step;
  - **not started** and **on hold:** everything else that is still active.
- **Release status, also called deployment status.** The tracker's ordered record of how far finished work
  has travelled: merged, staging, and so on. The notices say "deployment status", the operator's phrase.
  This document asks only for the first step, **merged**.

## 1. The problem

Today a person opens the tracker and sets the release status by hand after every merge. GAOS already knows
the three facts this needs:

1. **The merge.** The poller reads every review row that is not final. When GitHub says a pull request
   merged:
   - `recordRow` (`dashboard/fixprpoll.go:433-469`) calls `AdvancePullRequest`;
   - that call moves the row to `merged` under the store lock and stamps `FinalAt` the first time
     (`dashboard/pullrequests.go:216-251`; the check is `!wasFinal && prFinal(cur.State)` at :241).

   `recordRow` has two callers: the poll (`pollRow`, `fixprpoll.go:370-428`) and an admin's re-sync of a row
   the poller still reads (`ResyncRow`, `fixprpoll.go:570-576`, D-124). The webhook path writes no state
   (`pullrequests.go:339`).
2. **The task.** For a product in `GAOS_PR_TEMPLATE_PRODUCTS`, `recordRow` re-reads the body and calls
   `ApplyBundleLinks` **before** `AdvancePullRequest` (`fixprpoll.go:440-447`).
3. **Whether the code is a task of the bound product.** `trackerLink.check` runs one `GetTask`. It answers
   `ok` only for an active task whose product code is the binding's own (`tasktracker.go:1037-1067`; the
   comparison is at :1058).

What is missing is a contract call that writes the release status. The contract has only `ListPeople`,
`GetTask` and `AddComment` (`task-tracker-v1.proto:15-21`). BR-63 and the contract page also say that GAOS
never changes a task's state (`pustaka/docs/product/brd.html:1310`,
`pustaka/docs/integrations/task-tracker.html:44`).

The operator decided on 2026-12-04:

- **(a)** GAOS sets the release status to merged automatically.
- **(b)** The author gets a notice in the bell and on WhatsApp: "PR <GitHub link>, linked to task <code>
  (<task link>), has been merged".
- **(c)** The integration account may set the release status to **merged only**.
- **(d)** If the task is not development-done yet, the author gets a one-time link. It needs no sign-in and
  expires after 24 hours. It opens the full detail with two buttons: **Accept** (development-done, then
  merged) and **Reject** (nothing).

**What (c) and (d) together mean, and what they do not protect.** (c) limits the *release status*. (d) asks
for one more write: the *work state* development-done, made only after the developer accepts.

- **The nonce.** The second write needs a one-use nonce that the tracker issued for that task and person
  (§3.2 rule 5). The nonce stops anyone who calls the tracker **without** GAOS's credential. It does **not**
  stop the holder of GAOS's tracker credential. That holder can read assignees through `GetTask`, get a
  nonce with a plain `RecordMerge` on any in-development task, and redeem it.
- **What does protect.** Against the credential holder, the real controls are:
  - the tracker may grant `mark_dev_done` **separately**, or not at all (§3.2 rule 3);
  - its history marks every such write as made through GAOS by an unauthenticated link holder (§3.2 rule 6);
  - the credential is deployer-installed and kept at 600 under `GAOS_TRACKERS_DIR` (BR-73).
- **The cost.** Granting `mark_dev_done` to GAOS means trusting GAOS and its host with "development-done on
  any assignee's behalf" for the bound products. The operator accepts that by granting it (§12, risk 2).

## 2. What changes, in short

1. **The contract** gains one method, `RecordMerge`, and three fields on `Task`.
2. **At the merge.** When `AdvancePullRequest` moves a review row of a GitHub repository with a task code from
   open to merged, it freezes `MergeCode` and marks the row `pending`. It does this in the same locked
   write.
3. **On every poll pass**, a sweep in `mergewriteback.go` does two things.
   - It maintains live confirmations: it expires them, retries interrupted sends, and finishes interrupted
     rejects.
   - For each ready wait, it:
     - confirms the code and the author's assignment with a fresh `GetTask`;
     - calls `RecordMerge(code, product_code, pr_url, person_id, mark_dev_done=false)`;
     - records the outcome on the carrier;
     - tells the author.
4. **On "needs development-done"**, the tracker returns a nonce. GAOS mints its own token, stores only the
   token's SHA-256, and sends `<GAOS_PUBLIC_URL>/m#<token>` to the author's own tracker number. The token sits
   in the fragment, which a browser never sends to a server.
5. **The page.** `GET /m` is a static shell. Its script posts the token to `POST /m/look` (show) and to
   `POST /m/act` (accept or reject).
6. **Storage and rules.**
   - Schema `26-merge-confirm.sql` adds eight properties to `PullRequest`, and no type.
   - No event type changes.
   - BR-63, BR-68, BR-73 and BR-75 are amended, and BR-76 is new. D-118 (1)'s "fields only" rule for v1 is
     amended (§6).

## 3. The contract change

### 3.1 The file

`pustaka/docs/downloads/task-tracker-v1.proto`. **Lines 5–7** become:

```
// HTTP Basic on every call; a task outside the credential's products answers NOT_FOUND exactly as
// a missing one; UNAUTHENTICATED or PERMISSION_DENIED refuse the credential, except on RecordMerge,
// where PERMISSION_DENIED or UNIMPLEMENTED means the method (or, with mark_dev_done, that half of it)
// is not granted; RESOURCE_EXHAUSTED means stop calling; one uncompressed answer of at most 1 MiB.
```

**Line 8** becomes `// v1 may gain new fields, methods and enum types; a published enum never gains a
value.`

```proto
service TaskTracker {
  ...
  // RecordMerge: the pull request(s) naming the task merged. Idempotent; never moves the release
  // status past merged. Rules: integrations/task-tracker.html#record-merge.
  rpc RecordMerge(RecordMergeRequest) returns (RecordMergeResponse);
}

message Task {
  ...                                   // fields 1-4 unchanged
  string url = 5;                       // the task's page for a person; "" when none
  string title = 6;                     // one line; "" when none
  repeated string assignee_ids = 7;     // Person.id of every assignee; empty when the tracker does not say
}

message RecordMergeRequest {
  string task_code = 1;
  string product_code = 2;  // the binding's tracker product; a task of another product is NOT_FOUND
  string pr_url = 3;        // https://github.com/<owner>/<repo>/pull/<n>, for the tracker's history
  string person_id = 4;     // the Person.id of the pull request's author; required
  bool mark_dev_done = 5;   // only with confirm_nonce
  string confirm_nonce = 6; // with mark_dev_done: redeem it; without: void it (a Reject)
}

enum MergeOutcome {
  MERGE_OUTCOME_UNSPECIFIED = 0;
  MERGE_OUTCOME_RECORDED = 1;        // the task is now at merged (and development-done, if asked)
  MERGE_OUTCOME_ALREADY = 2;         // it was at merged or later; nothing written
  MERGE_OUTCOME_NEEDS_DEV_DONE = 3;  // it is in development; nothing written; confirm_nonce issued
  MERGE_OUTCOME_REFUSED = 4;         // nothing written; reason says why
}

message RecordMergeResponse {
  MergeOutcome outcome = 1;
  Task task = 2;            // the task as it now stands
  string reason = 3;        // one line for a person; "" unless REFUSED
  string release_label = 4; // the release status now, as the tracker names it; for ALREADY
  string confirm_nonce = 5; // for NEEDS_DEV_DONE: one use, 24 hours, bound to task and person
}
```

TC-1004 (`TestTheTrackerCodecMatchesTheContract`) is amended in the same change. It now holds every new
path, field number and `MergeOutcome` value to the file.

### 3.2 The rules a tracker must follow (new section `integrations/task-tracker.html#record-merge`)

1. **Scope.** A task outside the credential's products, **or whose product is not `product_code`**, answers
   `NOT_FOUND`.
2. **The person.** `person_id` must name an active person who is an **assignee** of the task. Otherwise the
   answer is `REFUSED` ("the author is not assigned to the task").
   - This applies on every call.
   - GAOS also checks it whenever `GetTask` reports assignees (§4.2 step 4). For a tracker that reports
     none, this rule is the only check.
3. **Merged only, and a separate grant.**
   - A plain `RecordMerge` sets the release status to its first step and to nothing else.
   - `mark_dev_done=true` is a **separate** permission, which the tracker may withhold. Without it, the
     answer is `PERMISSION_DENIED`.
   - Neither grant gives any other way to change a release status or a work state.

   These are requirements on the tracker. GAOS cannot enforce them.
4. **`mark_dev_done=false`.**

   | Task | Answer |
   |---|---|
   | development-done, release status below merged | `RECORDED` |
   | release status at merged or later | `ALREADY`, with `release_label` |
   | in development | `NEEDS_DEV_DONE`; nothing written; `confirm_nonce` issued |
   | not started, on hold | `REFUSED` |

   - A tracker with no separate development-done step treats "finished" as development-done, answers
     `REFUSED` for an unfinished task, and never answers `NEEDS_DEV_DONE`.
   - A plain call that carries a `confirm_nonce` **voids** that nonce: GAOS sends one on a Reject.
5. **`mark_dev_done=true`** needs a `confirm_nonce` that the tracker issued for this task and this
   `person_id`, no older than 24 hours.
   - The tracker uses the nonce up **atomically**: of two concurrent calls with one nonce, at most one
     writes.
   - It moves the task from in development to development-done on the person's behalf, under every rule it
     applies to that person, then records merged, and answers `RECORDED`.
   - **A nonce that was already redeemed successfully,** presented again for the same task and person,
     answers `RECORDED` (or `ALREADY`) and writes nothing. GAOS relies on this when a timed-out accept is
     retried (§5.6).
   - **A voided, expired or unknown nonce** answers `REFUSED` ("the confirmation is not valid").
   - **The call is GAOS's claim** that the person accepted on its page. It is not proof of consent.
6. **History.** Every write is recorded in the tracker's own history as made "through the GAOS integration",
   with the `pr_url`.
   - A `mark_dev_done` write adds "accepted through a one-time link sent to <person>; the holder was not
     authenticated".
   - No write is ever recorded as a session of the person.
7. **Idempotence.** The same plain request twice writes at most once.
8. **Not granted.** A tracker that does not implement the method, or a credential not granted it, answers
   `UNIMPLEMENTED` or `PERMISSION_DENIED`. `RESOURCE_EXHAUSTED` means stop calling (§4.6).

### 3.3 Why a new method

`AddComment` (`task-tracker-v1.proto:67-72`) writes text, not a field. A dedicated method keeps the write
narrow:

- one value, in one direction;
- scoped by product and by assignee;
- with the development-done half separately grantable.

## 4. GAOS: the merge write-back

### 4.1 Marking and freezing at the step

`PRFields` gains `CodeBefore string`. `recordRow` sets it to `r.TaskCode`: the row as read before this poll's
`ApplyBundleLinks`.

The open→final branch of `MemStore.AdvancePullRequest` (`pullrequests.go:241-250`) already plans a QA row's
merged run (:243-248). It gains:

```go
if cur.Kind == PRKindReview && cur.State == PRStateMerged && cur.TaskCode != "" && cur.MergeNote == "" &&
    forgeOfEntry(cur.Repo) == forgeGitHub { // GitLab is a non-goal (forge.go:96)
    cur.MergeCode = cur.TaskCode
    cur.MergeNote = MergePending
    if f.CodeBefore != "" && f.CodeBefore != cur.TaskCode {
        cur.MergeNote = MergeCodeChanged // the body named another code until this very read
    }
}
```

The mark is written in the same transaction as the state change: `ArcadeStore.AdvancePullRequest` calls
`s.mutate` (`pullrequests.go:256`), and `mutate` (`store_arcade.go:679`) persists `Result.PullRequests`.

- **Both callers of `recordRow` mark the row, and neither calls the tracker.** Only the sweep does (§4.2).
- **`codechanged`:** the body changed its code at the very read that saw the merge.
  - The sweep gives this row T3, "the task code changed when the pull request merged; nothing recorded", and
    sets it to `refused`.
  - The tracker is not called.
- **Not marked:**
  - rows that merged before v0.89.0;
  - a row that closed unmerged;
  - a GitLab row.

### 4.2 The sweep

`(*fixPRPoller).Pass` (`fixprpoll.go:199`) gains a last step, `p.mergeSweep(ctx, now)`, in the new file
`dashboard/mergewriteback.go`. The sweep uses `p.alert.nt` (`bundles.go:485-488`, set at `main.go:621`). A
pass is one goroutine, so two sweeps never overlap.

**Every store write here is a compare-and-set** on `MergeNote` (`MergePatch.IfNote`, §5.3). A row that the
page changed since the sweep read it answers `errMergeConflict`, and the sweep leaves it alone.

**Budget.** At most **5 tracker calls per pass**, counting `GetTask` and `RecordMerge` alike.

- A wait starts only when 2 calls remain.
- Waits are taken in order of oldest ready time, then smallest carrier key.
- A wait that **was started** and ends the pass still pending gets `nextTry = now + 5 min`. A wait the budget
  never started gets no delay.
- `nextTry` and `lastReason`, keyed by product and code, live on the poller and are lost on restart.

**Step 0: maintain the confirmations.** It looks only at carriers whose `MergeNote` is `minting` or
`confirm`:

- **Interrupted mint:** `minting` for more than 2 minutes (`ConfirmExpires - 24h`). Apply `ClearConfirm` and
  set `pending`. A token nobody received never stays live.
- **Expired:** `confirm`, `now >= ConfirmExpires`, and either unused, or `accepting` for at least 30 s.
  - Finish it: `ClearPerson`, remove the nonce from `ConfirmTask` (§5.2), and set `expired`.
  - Send T3 to the author: "nobody confirmed within 24 hours".
  - An `accepting` younger than 30 s is left alone. Its accept is still running.

**For each wait** (the pending rows of one `(ProductID, MergeCode)`), in order:

1. **`codechanged` rows** are handled one by one (§4.1) and leave the wait.
2. **Wait for siblings.** If a sibling is `open` or `draft` and inside the poll window
   (`pullRequestPollSeconds`, `fixprpoll.go:378-381`), the wait is not ready. Nothing happens and
   `lastReason` is "waiting for another pull request". This step has no 24-hour limit: ruling (e) waits as
   long as a sibling stays open in the window. A sibling that closes unmerged ends the wait as well.
3. **Give up a day after it became ready.** If the ready time is more than 24 hours old, the carrier becomes
   `skipped`, whatever kept it pending, and the other rows become `grouped`.
   - If `lastReason` is `nomerge` or "credential refused", a cause no developer can fix, the T3 goes to the
     bell only (`RaiseMerged`). The cause also shows on the Integrations row (§4.6).
   - Otherwise the author gets T3: "GAOS could not record it within 24 hours (<lastReason>, or 'unknown'
     after a restart)".
4. **Readiness, the code, the author.** First `m := p.st.Master(ctx, productID)`. Then these checks, in
   order; the first one that applies decides.

   | Check | Result |
   |---|---|
   | `l.binding(m)` answers none, or the product is not in `templateProducts()` | `off`, silent |
   | `l.conn(b.Connection)` missing, `c.cl == nil`, or `!c.allows(m.ID, b.ProductCode)` | `off`, silent |
   | `c.cl.breaker() != ""`, or `c.mergePaused(now)` (§4.6) | pending, `lastReason` = the pause's cause |
   | the people directory has not loaded, or its last refresh failed (`trackerPeople.loaded`, `.lastErr`) | pending, "task tracker directory not loaded" |
   | `chk, err := l.check(ctx, c, b, code, true)` answers `unchecked` or an error | pending, "task tracker unavailable" |
   | it answers `unknown` and `carrier.Alerted == alertUnknownTask` | `unknown`, silent: told while open (`bundles.go:528-560`) |
   | it answers `unknown` otherwise | `unknown`, T3 "the task tracker does not know task <code>" |
   | `person, ok := c.people.login(carrier.Author)` finds nobody (`tasktracker.go:773`, verified, unique logins, :704-716) | `refused`, T3 "the author has no linked account in the task tracker" |
   | `chk.Assignees` is non-empty and does not hold `person.ID` | `refused`, T3 "the author is not assigned to the task", in the bell only (no WhatsApp) |

   `taskCheck` gains `URL`, `Title` and `Assignees`, filled from the new `Task` fields. Every notice and
   `ConfirmTask` take the title and link from this `GetTask`, unless a later `RecordMerge` answer carries
   newer values.
5. **Live link.** If a carrier of the same product and code is in `confirm`, has not expired, and has
   `ConfirmPerson == person.ID`:
   - this wait's rows all become `grouped`;
   - no call is made and no notice is sent; that link covers them.

   A wait whose author is a different person goes on and may get its own link.
6. **Call.** `c.cl.recordMerge(ctx, code, b.ProductCode, githubPRURL(owner, repo, num), person.ID, false,
   "")` through `callMerge` (§4.6), with `trCallTimeout` (`tasktracker.go:50`), using the carrier's URL
   (`publicurl.go:43`).
   - The outcome goes on the carrier (§4.3).
   - When the carrier leaves `pending`, the other rows become `grouped` in the same pass (CAS from
     `pending`).
   - One notice goes to the carrier's author.

**Delivery.** If GAOS crashes after the call but before the store, the carrier is still pending and is called
again. The plain call is idempotent (§3.2 rule 7), so the author may get a second notice (§12, risk 5).

### 4.3 The outcomes

`MergeNote` is a closed vocabulary.

| `MergeNote` | Set when | The author gets |
|---|---|---|
| `pending` | the open→merged step, or a cleared `minting` | nothing yet |
| `codechanged` | the code changed at the merge read (§4.1) | (becomes `refused` with T3) |
| `grouped` | the carrier of its wait left `pending`, or a live link covers it | nothing |
| `off` | no binding, not template-listed, or no usable connection | nothing |
| `unknown` | `check` answered `unknown`, or `RecordMerge` answered `NOT_FOUND` | T3, unless already alerted |
| `skipped` | still pending 24 h after the wait became ready | T3 (bell only for `nomerge` or credential causes) |
| `recorded` | `RECORDED` | T1 |
| `already` | `ALREADY` | T1′ |
| `minting` | a token is stored and its send has not finished (§5.1) | nothing yet |
| `confirm` | the link was sent | T2 |
| `expired` | a `confirm` passed `ConfirmExpires` (step 0) | T3 |
| `refused` | `REFUSED`, `INVALID_ARGUMENT`, no person, not an assignee, code changed at merge, link undeliverable, confirmations not granted, or a reject | T3 with the reason (none after a reject) |
| `unchecked` | the answer had no outcome, or one GAOS does not know (D-118 (1)) | nothing; a log line |

`nomerge`, auth, unavailable and paused answers all leave the carrier **pending**. Step 3 bounds that.

### 4.4 The notices

Every notice uses the kind `pr:merged`.

- **`<pr>`** is the carrier's `owner/repo#n`. If the wait had other rows still marked `pending` with the same
  code when the carrier left `pending`, they are named after it: `<pr> (with owner/repo#m, …)`, listing up to
  three, then `and N more`.
- **`<task link>`** is the URL when it passes §4.7. When it does not, the WhatsApp text leaves out the
  parenthesis and its contents.
- **Tracker text.** The tracker's title, `reason` and `release_label` pass through `defangDots`
  (`notify.go:392`) before they go into any WhatsApp line. A value that a tracker user controls can never
  become a second link next to GAOS's own.
- **T1:** `PR <pr>, linked to task <code> (<task link>), has been merged; its deployment status is now MERGED`
- **T1′:** `PR <pr>, linked to task <code> (<task link>), has been merged; its deployment status is already <release_label>`. An empty label reads "further along".
- **T2:** see §5.1.
- **T3:** `PR <pr>, linked to task <code> (<task link>), has been merged; its deployment status was not changed: <reason>`
- **Bell text.** The same sentence without the parenthesis.
- **`cardID`.** The carrier's `TaskID` (its review card), or `""`.

Only the carrier's author is told (§13).

### 4.5 The author-only route

`NotifyPR` (`notify.go:295-356`) routes a `pr:` kind through Contacts, then the tracker directory, then the
group (`notify.go:318-331`). An empty destination becomes the pinned group (`wa.go:350-352`). A `pr:merged`
notice must never reach a group. So `notify.go` gains these:

```go
// notifyPRCore: raise first; then, only when n.wa != nil, n.wa.covers(productID), the kind is neither
// quiet nor bell-only, and dest is a person, one WhatsApp line. Answers the send's error (nil when
// nothing was sent). Never sends to "" or to a group id.
func (n *notifier) notifyPRCore(ctx context.Context, productID, owner, repo string, num int, kind, cardID,
    bellText, waText, dest, alias string) error
// NotifyMerged: the author-only route for kind pr:merged. login is the carrier's Author; no GitHub call.
func (n *notifier) NotifyMerged(ctx context.Context, productID, owner, repo string, num int, login, cardID,
    bellText, waText string) error
// NotifyPRLink: a line holding a capability, to exactly dest; dest must be a person.
func (n *notifier) NotifyPRLink(ctx context.Context, productID, owner, repo string, num int, cardID,
    bellText, waText, dest, alias string) error
// RaiseMerged: a bell entry only.
func (n *notifier) RaiseMerged(ctx context.Context, productID, owner, repo string, num int, cardID, bellText string)
```

A **person destination** is a number that matches `trNumberPattern`, or a JID ending in `@s.whatsapp.net`.

`NotifyMerged` picks the destination like this:

1. **The author has a Contact.** Resolve it through `destFor` (`notify.go:219-243`).
   - If the result is a person, send there, under the Contact's alias.
   - If it is not, the notice is bell only. The Contact's choice is respected, and nothing falls through to
     the tracker number.
   - `NotifyOn` is not consulted, because `pr:merged` is not in `notifyKindDocs`.
2. **No Contact.** Use the author's usable tracker person, under `"ext:" + sanitizeIDPart(p.Username)` (as at
   `notify.go:87`).
3. **Otherwise,** the notice is bell only.

Every path:

- appends today's suffix (`notify.go:334-340`);
- records `ContactNotified` with the alias only;
- logs `wa: notify <alias> sent|failed`, never the text or the destination.

Existing kinds keep their routing.

### 4.6 `RecordMerge` has its own pause, apart from the shared breaker

`do` (`tasktracker.go:502-570`) is split in two.

**The transport half:**

```go
func (c *trackerClient) doRaw(ctx context.Context, path string, req []byte, timeout time.Duration) (m pbMsg, httpStatus int, grpcCode int, err error)
```

It does the transport, the framing and the decoding.

**The mapping half:**

- **`call`** keeps today's mapping (`:541-561`) and calls `record` exactly as now.
- **`callMerge`** maps the result itself and **never calls `record`**. The shared breaker and the auth latch
  (`trAuthLatch`, :56) never see `RecordMerge`.
- **The traffic record** is emitted after mapping, with the mapped error. That replaces the deferred
  `trOutcome` inside `do` (:517-520).

**The pause state.** `trackerConn` gains these fields, read and written under `mergeMu`:

- `mergeMu sync.Mutex`
- `mergePauseUntil time.Time`
- `mergePauseWhy string`
- `mergeBackoff time.Duration`
- `devDoneOffUntil time.Time`

**How `callMerge` maps each answer:**

| Raw answer | Plain call (`mark_dev_done=false`) | Accept (`mark_dev_done=true`) |
|---|---|---|
| HTTP 200, gRPC 0 | the decoded answer; reset the backoff | the decoded answer |
| gRPC 12; HTTP 404 or 501 | `errTrackerNoMerge`; pause 1 h (`nomerge`) | same |
| gRPC 7 | `errTrackerNoMerge`; pause 1 h (`nomerge`) | `errTrackerNoDevDone`; `devDoneOffUntil = now+1h`; **no pause of plain writes** |
| gRPC 8 | `errTrackerPaused`; pause 1 h ("asked to stop") | same |
| gRPC 16 | `errTrackerAuth`; pause 5 min ("credential refused") | same |
| gRPC 5 | `errTrackerNotFound` | same |
| gRPC 3 | `errTrackerInvalid` | same |
| anything else, or a timeout | `errTrackerUnavailable`; backoff 1 min, doubling up to 30 min | same |

**While `devDoneOffUntil` is in the future,** the sweep mints no link (§5.1 precondition 6).

**Visible to the operator.** `TrackerConnRow` (`view.go:568`) gains `MergeState`. It holds `""`, `nomerge`,
"asked to stop", "credential refused", "unavailable" or "confirmations not granted". `integrations.go:386`
fills it, and `templates/backoffice.html` shows it on the connection's row next to `Breaker`.

`trErrorClass` (:121-138) and `trOutcome` (:488-500) gain the classes `nomerge` and `nodevdone`.

### 4.7 What GAOS accepts from the tracker

- **The `web` profile file.** It is optional and sits beside `endpoint`. `loadTrackerProfile`
  (`tasktracker.go:248-308`) reads it with the same size and permission checks as the other profile files.
  It holds one line, `https://host[:port]/[path/]`: the scheme must be https, the host must not be empty,
  and the line must end with `/`.
  - A malformed file sets `trackerConfig.webWhy` to the fixed string `"the web file is not an https base
    ending in /"`. It never echoes the file's content and never sets `why`, so the profile stays usable.
  - The Integrations row shows `webWhy`, and task links are then dropped.
- **`Task.url` is shown only when** all of these hold:
  - `url.Parse` succeeds;
  - its scheme and host equal the web base's exactly;
  - its path starts with the web base's path;
  - it is at most 300 bytes, with no whitespace or control characters.
- **Free text.** `Task.title`, `reason` and `release_label` pass through `afLineText(s, 200)`
  (`pullrequests.go:296`) and `stripBR53` (`defects.go:275`). They also pass through `defangDots` when they go
  into WhatsApp (§4.4).

The tracker's web host is visible to anyone holding a link, on the page (§5.5). That is the price of the task
link (BR-68).

## 5. The confirmation link

### 5.1 Minting and sending (on `NEEDS_DEV_DONE`)

**Preconditions, in order.** A failure sets the carrier to `refused` and sends T3 with the reason shown. **No
token is minted.**

| # | Check | Reason in T3 |
|---|---|---|
| 1 | `GAOS_PUBLIC_URL` is set **and https** (`notify.go:42-43`; `parsePublicURL` also accepts `http://localhost`, `publicurl.go:24-27`) | "GAOS has no public https address to link to" |
| 2 | `n.wa.covers(productID)` | "WhatsApp is not available to send the confirmation link" |
| 3 | the gateway is not reached over public http (`n.wa.cfg.publicHTTP`, `wa.go:78`), **unless** `GAOS_WA_CONFIRM_LINK_OVER_HTTP=1` (ruling (f)). `waConfig.confirmLinkHTTP` is read only when `publicHTTP` is true, as D-131 reads `alertFindingsHTTP` (`wa.go:110`) | "the WhatsApp gateway is not private enough for a confirmation link" |
| 4 | `person.usable()` (`tasktracker.go:582`) | "the author has no WhatsApp number in the task tracker" |
| 5 | the answer carries a `confirm_nonce` of 1–128 bytes | "the task tracker issued no confirmation" |
| 6 | `c.devDoneOffUntil` is not in the future (§4.6) | "the task tracker does not accept confirmations from GAOS" |

**Then:**

7. **Mint.** Draw 32 bytes from `crypto/rand` and encode them as unpadded base64url (43 characters). The token
   is never logged.
8. **Store first.** `SetMergeState` on the carrier (CAS from `pending`) sets:
   - `ConfirmHash`: the lowercase hex SHA-256 of the token;
   - `ConfirmPerson`: `person.ID`;
   - `ConfirmExpires`: now + 24 h;
   - `ConfirmTask`: the JSON `{"code","product","conn","nonce","title","url"}`;
   - `MergeNote = "minting"`.

   **If this write fails, nothing is sent,** and the carrier stays pending.
9. **Send.** Call `NotifyPRLink(ctx, productID, owner, repo, num, cardID, bellText, waText, person.jid(),
   "ext:"+sanitizeIDPart(person.Username))`.
   - `bellText`: `PR <pr>, linked to task <code>, has been merged, but the task is still in development; a
     confirmation link was sent to the author`.
   - `waText`, with **the link on line 2**:
     ```
     Task <code>: your pull request merged while the task is in development. Confirm it (one use, 24 hours):
     <GAOS_PUBLIC_URL>/m#<token>
     <task title, defanged> (<task link>)
     ```
     It is followed by the usual suffix. `trimLines` cuts the end (`wa.go:49`, `:428-445`). Line 1 is at
     most 200 runes, and line 2 is at most `len(GAOS_PUBLIC_URL) + 47`.
10. **Afterwards.**
    - On success, CAS `minting` → `confirm`. The wait's other rows become `grouped`.
    - On failure, `ClearConfirm` and `refused`, and `RaiseMerged` with T3 "the confirmation link could not
      be delivered".
    - After a crash, step 0 clears it later.

### 5.2 Stored properties (schema `26-merge-confirm.sql`)

```sql
-- 26 · The merge write-back (D-132; docs/designs/merged-pr-task-status.md §4-§5).
CREATE PROPERTY PullRequest.mergeNote      IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.mergeCode      IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmHash    IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmPerson  IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmExpires IF NOT EXISTS LONG;
CREATE PROPERTY PullRequest.confirmUsedAt  IF NOT EXISTS LONG;
CREATE PROPERTY PullRequest.confirmOutcome IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmTask    IF NOT EXISTS STRING;
```

- **Counts.** Eight properties and no type, so the counts at `schema_test.go:47-49` stay 34, 3 and 38.
- **Migration.** The deploy's schema step (`deploy/schema/apply.sh`, which applies `[0-9]*.sql` by glob) is
  the whole migration.
- **What a finished token keeps.** When a token finishes (accepted, refused, rejected, expired), `ClearPerson`
  runs, and `ConfirmTask` is rewritten without its `nonce` key. The code, title and URL stay for the "used"
  and "expired" fragments. A finished row therefore holds no person id and no nonce. No display name is ever
  stored; the page reads it from the directory (`c.people.person(id)`, `tasktracker.go:763`).
- **Where the fields live.**
  - The `PullRequest` struct (`pullrequests.go:35-70`).
  - `writePullRequest` and `loadPullRequests` (`store_arcade_pullrequests.go:11-70`, including its column
    list at :61).
  - `artifacts/v1/gaos-arcadedb-model.html`, next to `capSkippedAt` (:1741).
- **Never shown.** No back-office page renders them and no API returns them (`/prs` rows are built field by
  field, `prview.go:310-330`).
- **Lookup by hash.** MemStore keeps `confirmByHash map[string]string`, from hash to key. Every write that sets
  or clears `ConfirmHash` maintains it, `PrunePullRequests` (`pullrequests.go:265`) removes pruned keys from
  it, and `restorePullRequests` (:287) rebuilds it at load. A dangling entry answers `ErrNotFound`.

### 5.3 Store methods (exact)

```go
SetMergeState(ctx context.Context, productID, key string, p MergePatch) (Result, error) // errMergeConflict on IfNote mismatch
MergeConfirmByHash(ctx context.Context, hash string) (PullRequest, error)              // ErrNotFound when none
UseMergeConfirm(ctx context.Context, hash, action string, now time.Time) (PullRequest, ConfirmState, Result, error)

type MergePatch struct {
    IfNote                      string // required: the MergeNote the caller read
    Note, Code                  string // "" leaves the field
    Hash, Person, Task, Outcome string // "" leaves the field
    Expires, UsedAt             int64  // 0 leaves the field
    ClearPerson  bool // empties ConfirmPerson only
    ClearUsed    bool // empties ConfirmUsedAt (ConfirmOutcome is set by the caller)
    ClearConfirm bool // empties all six: Hash, Person, Expires, UsedAt, Outcome, Task
    DropNonce    bool // rewrites ConfirmTask without its "nonce" key
}

type ConfirmState int // ConfirmUnknown, ConfirmExpired, ConfirmBusy, ConfirmCooling, ConfirmUsed, ConfirmValid
```

- **Order.** The CAS check runs first, then the clear flags, then the fields that are set.
- **Persistence.** Each MemStore writer returns the changed row in `Result.PullRequests`, so `ArcadeStore`
  persists it through `s.mutate`.
- **Replay.** `readOnly` answers `reject(replayRefusal)` from all three methods (as at
  `pullrequests.go:260-262`). The page then shows "GAOS is restarting; try again in a minute" (503).

### 5.4 The routes

| Route | Gate class | Body | What it does |
|---|---|---|---|
| `GET /m` | public | — | The static shell page. It never sees the token. |
| `POST /m/look` | public | `token` | Answers the state fragment (§5.5); changes nothing. |
| `POST /m/act` | public | `token`, `action` | Uses the token and acts (§5.6). |

- **Gate.** The three patterns join `publicPatterns` (`auth.go:516-524`), so they get the cross-origin check
  (`crossOriginOK`, `auth.go:643`).
- **Headers.** Each handler sets `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, `X-Robots-Tag:
  noindex, nofollow`, and this CSP, which replaces the gate's: `default-src 'none'; script-src 'self';
  style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'self'; form-action 'none';
  frame-ancestors 'none'`.
- **Input.**
  - Bodies are capped at 1 KiB (`http.MaxBytesReader`), and only `token` and `action` are read.
  - A token that does not match `^[A-Za-z0-9_-]{43}$`, or an `action` other than `accept` or `reject`, gets 400
    and the "unknown" fragment. Nothing is consumed.
- **Rendering.** Fragments are rendered by `html/template` (`render.go:11`), never with `template.HTML` for an
  external value.
- **Logging.** The traffic record holds no request body and no query (`auth.go:568-570`).

**The shell page** is `templates/confirm.html`.

- It is standalone, with `<base href="{{.Prefix}}/">` as at `page.html:29`, and has no top bar and no
  navigation.
- `render.go` needs no change: templates are parsed by glob (`render.go:57-63`).
- It loads `static/app.css` (existing classes only) and the new `static/confirm.js`, both with the `?v=`
  fingerprint (`staticV`).

**`confirm.js`** does three things:

1. reads `location.hash` and drops it with `history.replaceState`;
2. sends `POST m/look` with `fetch` and inserts the fragment;
3. on a button press, disables both buttons, sends `POST m/act`, and replaces the fragment.

With no hash, the page shows "unknown". A link preview fetches the shell only.

The `gaos-frontend` agent builds and reviews the page and the script, mobile-first
(`.claude/rules/frontend.md`).

### 5.5 The states

`UseMergeConfirm` (for `act`) and a read-only twin, `confirmStateOf(row, now)` (for `look`), apply **one**
order of checks:

1. **No row** → `ConfirmUnknown` (404): "This link is not valid."
2. **`MergeNote != "confirm"`**:
   - `minting` → `ConfirmBusy` ("Reload in a moment").
   - Anything else → `ConfirmUsed` (the outcome text below).
3. **`ConfirmOutcome` has the prefix `released:`, less than 60 s old** → `ConfirmCooling`: "The task tracker
   did not answer. Try again in a minute." No buttons.
4. **`ConfirmOutcome == "accepting"`, less than 30 s old** → `ConfirmBusy`: "Your answer is being sent to the
   task tracker. Reload in a moment."
5. **`now >= ConfirmExpires`** → `ConfirmExpired` (410): "This link expired on <date>." Shows the pull request
   reference and the task code; no buttons.
6. **Otherwise** → `ConfirmValid`. This covers an unused token, a released one after its cooldown, and an
   `accepting` older than 30 s.

**The valid fragment shows:**

- the pull request: `owner/repo#n`, its title, its author, when it merged, and a GitHub link;
- the task, from `ConfirmTask`: code, title, and link;
- "You are confirming as <display name>", from the directory at render time, or "the pull request's author";
- **Accept:** "The task tracker marks <code> development-done on your behalf, then sets its deployment status
  to MERGED";
- **Reject:** "Nothing changes in the task tracker. This link stops working";
- "Valid until <date time, Asia/Jakarta>".

**The used fragment** reads `ConfirmOutcome`:

- `accepted:recorded` → "Done on <date>: <code> is development-done and MERGED."
- `accepted:already` → "Nothing to do: <code> was already further along."
- `refused:<reason>` → "The task tracker refused: <reason>."
- `rejected` → "Rejected on <date>. Nothing was changed."
- `expired` → as in step 5.

### 5.6 Using the token (`POST /m/act`)

**The compare-and-set.** On `ConfirmValid` only, `UseMergeConfirm` sets `ConfirmUsedAt = now` and
`ConfirmOutcome` under the store lock:

- **On a reject**, in the same locked write:
  - `ConfirmOutcome = "rejected"`;
  - `ClearPerson` and `DropNonce`;
  - `MergeNote = "refused"`.

  It is one write, so there is nothing to interrupt.
- **On an accept**, `ConfirmOutcome = "accepting"`.

**Reject, after the write.**

1. Void the nonce at the tracker, best effort: `recordMerge(code, product, prURL, person, false, nonce)`
   through `callMerge`, with the person and nonce read before the write. GAOS does not wait for, or act on,
   the answer.
2. Show "Rejected. Nothing was changed in the task tracker."
3. Log `merge confirm: <owner>/<repo>#<n> rejected from <source>`.

No notice is sent.

**Accept.** The steps share one deadline of **25 seconds**, which is less than the 30-second busy window:

1. **Binding.** Use the stored `code`, `product`, `conn` and `nonce`. If the product's binding now names
   another connection or product code, the result is `refused:the product's task-tracker binding changed`.
   No call is made.
2. **Readiness.** Run the rows of §4.2 step 4:
   - no binding, or no usable connection → `refused:the task tracker is no longer connected`;
   - a paused connection, an open breaker, or an unloaded directory → **released**;
   - `devDoneOffUntil` in the future → `refused:the task tracker does not accept confirmations from GAOS`.
3. **Re-check** with `l.check(ctx, c, b, code, true)`:
   - `unknown` → `refused`;
   - `unchecked`, or an error → released;
   - a non-empty assignee list without `ConfirmPerson` → `refused:you are no longer assigned to the task`.
4. **Call** `c.cl.recordMerge(ctx, code, product, prURL, ConfirmPerson, true, nonce)` through `callMerge`.

**Released** means: `ClearUsed`, `ConfirmOutcome = "released:<unix>"`, and `MergeNote` stays `confirm`. The
person and the nonce are kept. Rule 5's replay clause makes a retry correct even when the timed-out call
succeeded.

**Results.** The finishing write is a CAS from `confirm`:

| Result | `ConfirmOutcome` / `MergeNote` | Fragment | Notice |
|---|---|---|---|
| `RECORDED` | `accepted:recorded` / `recorded` | "Done. <code> is development-done and its deployment status is MERGED." | T1 |
| `ALREADY` | `accepted:already` / `already` | "Nothing to do: <code> is already at <release_label>." | T1′ |
| `REFUSED`, `NEEDS_DEV_DONE`, `INVALID_ARGUMENT`, `NOT_FOUND`, `nomerge`, auth, `unchecked` | `refused:<reason>` / `refused` | "The task tracker refused: <reason>." | none |
| `errTrackerNoDevDone` | `refused:the task tracker does not accept confirmations from GAOS` / `refused` | as stated | none |
| unavailable, timeout, paused | released | "The task tracker did not answer. Nothing changed; try again in a minute." | none |

**Every finished result** also applies `ClearPerson` and `DropNonce`.

**If the finishing CAS fails** after a `RECORDED` or `ALREADY` answer (step 0 expired the row meanwhile):

- the accept rewrites the outcome with `IfNote` set to the value it just read (`expired`);
- it **still sends T1**;
- it logs `merge confirm: outcome written over <note>`.

The person is never told the opposite of what happened.

**After an accept,** T1 or T1′ goes with `NotifyPRLink` to the person's **own tracker number**, not through a
Contact. The text adds: "If this was not you, ask your task controller to undo it in the task tracker." If
the person is no longer `usable()`, the bell keeps the line, and the log names the alias.

**The log line** is `merge confirm: <owner>/<repo>#<n> accepted from <source>: <outcome>`.

- `<source>` is `jenkinsSource(r)` (`staging.go:276-296`). It is trustworthy only behind the edge and
  Traefik's trusted-proxy list (D-106).
- It is the only GAOS-side trace of who used a link. It is kept as long as the container logs are, the same
  as every other GAOS log line.

### 5.7 Rate limit

- **The limiter.** One limiter in `mergeconfirm.go` covers the three `/m` routes: 30 requests a minute per
  source (`jenkinsSource(r)`, an IPv4 address or an IPv6 /64).
- **The table.** It holds at most 10,000 sources and resets each minute. When full, it evicts the oldest
  window.
- **Over the limit:** 429, with no lookup.
- **No instance-wide bucket.** Lookups are index hits (§5.2).

## 6. Business rules and decisions

**BR-63.** "and never changes a task's status" becomes:

> … and, per wait of merged pull requests naming the task, one `RecordMerge` carrying the bound product's
> code and the author's person id, for a task assigned to that person; it moves the release status to merged
> and no further. A second `RecordMerge` marks the task development-done. It needs the tracker's separate
> grant, and is made only after a holder of the one-time link sent to that author's tracker number accepted,
> with a nonce the tracker issued for that task and person. The person id and the nonce of a pending
> confirmation are stored on the pull request row until the link is finished or expires.

**BR-68** is amended four ways:

- The permitted link lines gain the confirmation link `<GAOS_PUBLIC_URL>/m#<token>`.
- A line may carry the task's tracker page inline, when its host is the connection's web base.
- A `pr:merged` line goes only to a person destination of its author, never to a group. Tracker text in it is
  defanged.
- The confirmation link is the one exception to "a line never holds anything only its recipient may see". The
  bell keeps the line without it.

**BR-73.** The connection profile gains an optional `web` file: the tracker's web base, from which task links
are accepted.

**BR-75.** `pr:merged` is sent to its author on WhatsApp (D-132).

**BR-76 (new).** A merge confirmation token:

- is 256 random bits;
- travels only in a URL fragment, and only its SHA-256 is stored;
- is used once, and expires 24 hours after it is minted;
- never appears in a path, a query, a log, an event, the bell or a back-office page;
- is sent only to the tracker WhatsApp number of the person it acts for;
- is never sent through a gateway reached over public http unless the operator opted in
  (`GAOS_WA_CONFIRM_LINK_OVER_HTTP=1`).

GAOS does not control the copies outside it:

- the gateway's message store;
- the GAOS sender account's chat history;
- the recipient's phone and its backups;
- with the opt-in, the network path to the gateway.

**D-118 (1)** is amended: v1 gains methods and enum types, as well as fields.

## 7. Change list

| # | File | Change |
|---|---|---|
| 1 | `pustaka/docs/downloads/task-tracker-v1.proto` | §3.1, lines 5–8 included |
| 2 | `dashboard/tasktracker.go` | `trPathRecordMerge` and field numbers; `doRaw`/`call`/`callMerge`; `recordMerge`; `errTrackerNoMerge`, `errTrackerNoDevDone`; `trErrorClass`/`trOutcome`; the merge pause on `trackerConn`; `trTaskRow` and `taskCheck` gain `URL/Title/Assignees`; the `web` file and `webWhy` |
| 3 | `dashboard/mergewriteback.go` (new) | `mergeSweep`, step 0, waits, carriers, texts, cleaners, mint |
| 4 | `dashboard/fixprpoll.go` | `Pass` calls `mergeSweep`; `recordRow` sets `PRFields.CodeBefore`; `nextTry`/`lastReason` |
| 5 | `dashboard/pullrequests.go` | 8 fields; `PRFields.CodeBefore`; the mark; `MergePatch`, `ConfirmState`; the three methods (MemStore, ArcadeStore, `readOnly`); the hash index in write, prune and restore |
| 6 | `dashboard/store.go` | the three methods on `Store` |
| 7 | `dashboard/store_arcade_pullrequests.go` | the 8 properties, written and loaded |
| 8 | `dashboard/schema/26-merge-confirm.sql` (new) | §5.2 |
| 9 | `dashboard/schema_test.go` | the comment at :43 |
| 10 | `dashboard/notify.go` | `notifyPRCore`, `NotifyMerged`, `NotifyPRLink`, `RaiseMerged` |
| 11 | `dashboard/wa.go` | `waConfig.confirmLinkHTTP` |
| 12 | `dashboard/contacts.go` | `KindPRMerged = "pr:merged"`, kept out of `notifyKindDocs` |
| 13 | `dashboard/mergeconfirm.go` (new) | the three handlers, the limiter, `confirmStateOf`, the CSP |
| 14 | `dashboard/main.go` | three `handle(...)` lines; the existing `srv.tracker` (`main.go:122`, set at :526) and `srv.nt` (:120) |
| 15 | `dashboard/auth.go` | the three patterns in `publicPatterns` |
| 16 | `dashboard/templates/confirm.html` (new) | the page and its fragments |
| 17 | `dashboard/static/confirm.js` (new) | §5.4 |
| 18 | `dashboard/view.go`, `dashboard/integrations.go`, `dashboard/templates/backoffice.html` | `TrackerConnRow.MergeState` and `.WebWhy`, filled and shown on the connection row |
| 19 | tests | `dashboard/tasktracker_test.go`, `dashboard/mergewriteback_test.go` (new), `dashboard/mergeconfirm_test.go` (new), `dashboard/store_conformance_test.go`, `dashboard/store_arcade_pullrequests_test.go`, `dashboard/wa_test.go`, `dashboard/contacts_test.go`, `dashboard/integrations_test.go` |
| 20 | `deploy/stacks/compose.prod.yaml` | `GAOS_WA_CONFIRM_LINK_OVER_HTTP: "${GAOS_WA_CONFIRM_LINK_OVER_HTTP:-}"`, next to :215 |
| 21 | `deploy/check-stacks.sh` | a `has`/`hasnt` pair, as at :363-364 |
| 22 | `artifacts/v1/gaos-arcadedb-model.html` | the 8 properties |
| 23 | `pustaka/docs/integrations/task-tracker.html` | `#record-merge`; the fields; the `web` file; rewrite of line 44 and of the "What a binding gives" table (:37-41) |
| 24 | `pustaka/docs/guide/connect-a-task-tracker.html` | implementing `RecordMerge`, the nonce, the replay clause, the separate grant, the `web` file |
| 25 | `pustaka/docs/integrations/pull-requests.html` | a "Merge write-back" section |
| 26 | `pustaka/docs/integrations/pr-agents.html` | `#quiet-notices`: `pr:merged` is sent to the author only; a `GAOS_WA_CONFIRM_LINK_OVER_HTTP` row next to :159 |
| 27 | `pustaka/docs/product/brd.html` | BR-63, BR-68, BR-73 and BR-75 amended; BR-76; "Seventy-six rules" |
| 28 | `pustaka/docs/product/decision-log.html` | D-132, with the D-118 (1) amendment noted on D-118; the entry count +1 |
| 29 | `pustaka/docs/product/qa-test-plan.html` | 30 new TC rows (§9); TC-1004's and TC-605's texts; the prose; the counts |
| 30 | `pustaka/docs/assets/toc/product.js` | the mirrored counts |
| 31 | `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js` | v0.89.0 |
| 32 | `.claude/rules/qa-test-plan.md` | the next free TC and the counts |

**Outside this repository.** The reference tracker implements §3.2, including the nonce, the void, the replay
clause, the separate grant for `mark_dev_done`, and the `Task` fields `assignee_ids`, `url` and `title`. It is
deployed **before** GAOS v0.89.0.

Until then, GAOS gets `nomerge`. Carriers stay pending, and after 24 h they become `skipped`, with T3 to the
bell only. The Integrations row shows `nomerge`. On rnd-v3, the operator also installs the `web` file and sets
`GAOS_WA_CONFIRM_LINK_OVER_HTTP=1` in the deploy shell (ruling (f)).

## 8. Edge and deploy

- **No edge change.** The token never reaches a path, and the edge proxies every path
  (`deploy/edge/gaos.conf:113`).
- **The routes exist on every instance.** On an instance without a tracker they answer "unknown", because no
  row ever holds a hash.
- **The deploy** is the usual tag deploy to both instances, with item 20.

## 9. Tests

TC numbers are taken from `main` at implementation time. Today they would be TC-1081 to TC-1110. Two
existing rows are amended: TC-1004 (the codec) and TC-605 (the WhatsApp env gates; it gains the
`confirmLinkHTTP` case in `wa_test.go`).

**Tracker client (phase 1)**

1. `TestTrackerRecordMergeCodec` (`tasktracker_test.go`): request and answer, including the nonce,
   `assignee_ids`, `url` and `title`.
2. `TestTrackerRecordMergeNeverTripsTheBreaker` (`tasktracker_test.go`):
   - the §4.6 table, row by row, leaves `breaker()` closed and sets the stated pause;
   - gRPC 7 with `mark_dev_done=true` sets `devDoneOffUntil` and does not pause plain writes;
   - gRPC 7 from `GetTask` still latches.
3. `TestTrackerWebBase` (`tasktracker_test.go`):
   - a malformed `web` file sets the fixed `webWhy` and leaves the profile usable;
   - a URL on another host, or one that would match only without the trailing slash, is dropped.

**Mark (phase 2)**

4. `TestMergeMarkOnTransition` (`pullrequests_test.go`):
   - open→merged with a code marks `pending` and freezes `MergeCode`;
   - a code that changed at that read marks `codechanged`;
   - none of these is marked: a row already merged at load, a QA row, a row with no code, a row closed
     unmerged, a GitLab row;
   - a re-sync that changes the body after the merge leaves `MergeCode` alone.
5. `TestMergeConfirmSurvivesARestart` (`store_arcade_pullrequests_test.go`): the eight fields and the hash
   index survive a reopen. It is skipped without `GAOS_ARCADE_TEST_URL`, like TC-1032.

**Sweep (phase 3, all in `mergewriteback_test.go`)**

6. `TestMergeSweepRecorded`:
   - one call carrying the binding's `product_code`, the GitHub URL and the person;
   - one T1 beginning `PR owner/repo#n`;
   - a second pass makes no call.
7. `TestMergeSweepWaitsForSiblings`:
   - an open sibling, found by code or by a planned bundle key, holds the wait past 24 h with no T3;
   - once it merges or closes unmerged, there is one call, and the notice names both rows;
   - the others become `grouped`.
8. `TestMergeSweepUnknownCode`: another product's task gives `unknown` and no call; T3 unless already
   alerted.
9. `TestMergeSweepAuthorChecks`:
   - no person, or a non-assignee, gives T3 and no call;
   - an empty assignee list skips the check;
   - an unloaded directory stays pending.
10. `TestMergeSweepNeverToAGroup`: each of these gets the bell entry and nothing on the WhatsApp fake:
    - no Contact and no person;
    - a Contact with `""`;
    - a Contact with `@g.us` while a usable person exists;
    - a Contact `tracker` with no number;
    - a product the notifier does not cover.
11. `TestMergeSweepNeedsDevDone`:
    - the hash and `ConfirmTask` (with the nonce) are stored, the token is not;
    - the link is on line 2, sent to the person's own number;
    - the link survives a 300-byte task link and long repository names;
    - the bell has neither `/m` nor `(`.
12. `TestMergeSweepLinkPreconditions`:
    - each of these gives T3 and no token: an http public URL, WhatsApp off, public-http without the opt-in,
      no number, no nonce, `devDoneOffUntil` in the future;
    - with the opt-in, the link is sent;
    - a failed send clears the token.
13. `TestMergeSweepOneLiveLinkPerTaskAndPerson`:
    - the same person's next wait is `grouped` with no call;
    - a different person gets their own link.
14. `TestMergeSweepMaintenance`:
    - an interrupted `minting` is cleared;
    - an expired `confirm` (unused, or `accepting` for ≥ 30 s) becomes `expired`, with T3, no person and no
      nonce;
    - an `accepting` younger than 30 s is left alone.
15. `TestMergeSweepPendingAndGiveUp`:
    - these stay pending: an open breaker, a merge pause, `unchecked`, an unavailable or auth `RecordMerge`;
    - `nextTry` applies only to waits that were started;
    - 24 h after the ready time, the carrier is `skipped` with T3; for `nomerge`, the T3 is bell only;
    - the budget of 5 holds, and no wait starts with 1 call left.
16. `TestMergeSweepCodeChanged`: T3 and `refused`, no call.
17. `TestMergeSweepCASConflict`: a page write between the sweep's read and its write is not overwritten.
18. `TestMergeTrackerTextDefanged`:
    - a title, reason or label holding `evil.example/x` or `https://…` is defanged in WhatsApp;
    - a multi-line title becomes one line.
19. `TestPRMergedNotOnContactsPage` (`contacts_test.go`): `pr:merged` is not in `notifyKindDocs`.
20. `TestIntegrationsShowsMergeState` (`integrations_test.go`): `MergeState` and `WebWhy` render on the
    connection row.

**Page (phase 4, all in `mergeconfirm_test.go`)**

21. `TestMergeConfirmLookChangesNothing`: two looks leave the row unchanged and make no tracker call.
22. `TestMergeConfirmAcceptOnce`:
    - one re-check, then one call with the stored code, product, person and nonce;
    - T1 with the undo hint goes to the person's number;
    - no person and no nonce remain;
    - a second act answers "used".
23. `TestMergeConfirmAcceptAlready`: `accepted:already`, with T1′.
24. `TestMergeConfirmReject`:
    - one write makes it `refused`, and clears the person and the nonce;
    - a best-effort void call carries the nonce;
    - "used" afterwards.
25. `TestMergeConfirmBindingAssigneeOrGrantChanged`: each gives `refused` with no `mark_dev_done` call.
26. `TestMergeConfirmExpiredUnknownMalformed`: 410, 404, and 400 with nothing consumed.
27. `TestMergeConfirmReleasedAndCooldown`:
    - unavailable releases the token and keeps the person and nonce;
    - an act within 60 s is "cooling down" and makes no call;
    - after 60 s the accept succeeds;
    - a replayed nonce answering `RECORDED` gives `accepted:recorded`.
28. `TestMergeConfirmAcceptRacesExpiry`:
    - an accept whose call succeeds after step 0 expired the row still writes `accepted:recorded` and sends
      T1;
    - a second act within 30 s is "busy".
29. `TestMergeConfirmHeadersLimitsEscaping`:
    - a foreign `Origin` gets 403;
    - every handler sets `no-store`, `no-referrer`, `noindex` and the strict CSP;
    - a body over 1 KiB is refused;
    - a hostile pull request title and task title render as text;
    - the 31st request in a minute from one source gets 429, while another source gets 200.

**Stack (phase 5)**

30. `check-stacks.sh`: the `has`/`hasnt` pair of item 21.

That is 29 Go rows and 1 `check-stacks.sh` row. The store conformance table (`storeContract`, TC-124/TC-125)
gains cases for the three methods, the CAS, the patch flags, `DropNonce`, the mark, and the index on write,
prune and restore. Those cases get no rows of their own.

## 10. Implementation phases

Each phase ends with `cd dashboard && go test ./...` green.

1. **Contract and client.** Items 1 and 2; tests 1–3. Exit: `go test -run
   'TestTracker|TestTheTrackerCodec' ./...`.
2. **Store and schema.** Items 5–9 and 22; tests 4 and 5; the conformance cases. Exit: `go test -run
   'TestMergeMark|TestMergeConfirmSurvives|TestStore|TestSchema' ./...`.
3. **Sweep, notices, Integrations.** Items 3, 4, 10–12 and 18; tests 6–20; TC-605. Exit: `go test -run
   'TestMergeSweep|TestMergeTracker|TestPRMerged|TestIntegrationsShowsMerge|TestWA' ./...`.
4. **Page.** Items 13–17; tests 21–29; the `gaos-frontend` review. Exit: `go test -run 'TestMergeConfirm'
   ./...`.
5. **Stack, registers, docs.** Items 20, 21 and 23–32. Exit, in order:
   - `./deploy/check-stacks.sh`;
   - `cd pustaka && go run . check ./docs && go test ./...`;
   - `./deploy/check-workspace.sh`, whose `QA register` line names the new highest TC.

## 11. Alternatives

1. **A `MergeConfirm` vertex type.** Rejected. The state belongs to one carrier row per wait, and a new type
   would change three counts.
2. **Hosting the page in the tracker.** Rejected. The tracker's API endpoint is private to the deployer, and
   the operator asked for the page in GAOS.
3. **The token in the path.** Rejected in round 1. Access logs record paths (`deploy/stacks/traefik.yml:66`),
   and link previews fetch them.
4. **Calling the tracker on every look.** Rejected. An unauthenticated request would cause an outbound call.
5. **Writing at each pull request's merge.** Rejected by ruling (e).
6. **Calling the tracker inside `recordRow`.** Rejected in round 1. A re-sync would wait on it, and an open
   breaker would lose the merge.
7. **Requiring a back-office sign-in.** Rejected. Developers have no back-office accounts, and (d) asks for no
   sign-in.
8. **Tokenless rows that share a carrier's lifecycle.** Rejected in round 3. Every terminal path had to
   cascade to them. `grouped` is terminal instead.
9. **A tracker that verifies the pull request on the forge before it issues a nonce.** Considered in round 4.
   It would stop a leaked GAOS credential from minting nonces, but it needs forge access in every tracker.
   The separate grant (§3.2 rule 3) is the lighter control, and (§1) states plainly what it leaves open.

## 12. Risks

1. **A forwarded or intercepted link.** Holding the link is enough to make one accept within 24 hours, on that
   one task, for its assignee. GAOS sends the stored nonce on the holder's behalf, so the nonce is no second
   factor against a link holder.
   - **Where the link exists:**
     - the gateway's store;
     - the sender account's chat history;
     - the recipient's phone and its backups;
     - with the opt-in, the network path (ruling (f)).
   - **The gateway credential.** It travels next to the token over that path, so with the opt-in on, the
     gateway credential is as good as every live confirmation.
   - **What limits the damage:**
     - the tracker's history marks the holder as unauthenticated;
     - the real person gets T1, with the undo hint, on their own number.
2. **A leaked GAOS tracker credential, or a compromised GAOS.** Where the tracker granted `mark_dev_done`, the
   holder can mint and redeem nonces, and so mark any in-development task of the bound products
   development-done for any of its assignees. The only limits are:
   - the separate grant;
   - the tracker's history;
   - the credential's file permissions.

   Granting `mark_dev_done` accepts this.
3. **A sibling that stays open** holds the task for as long as it stays open within the 90-day poll window
   (ruling (e)).
4. **A slow tracker:**
   - at most 2 calls per wait and 5 per pass, with backoff;
   - one re-check and one call per accept, inside 25 s, with a 60-second cooldown after a release.
5. **A crash between the call and the store.** The plain call is repeated, and the author may get a second
   notice.
6. **The code is trusted as the body states it at the merge.** A code that changed at that very read is
   refused (§4.1). A code changed earlier is accepted. The write still needs a task of the bound product
   assigned to the author.
7. **A GitHub login that changes hands.** A person's old login is re-registered by someone else, and the
   tracker still lists it as verified. That person's tasks could then get confirmation links for work they did
   not do. The assignee rule and the need to Accept limit this, and the fix belongs to the tracker's
   verification.

## 13. Non-goals

- Release steps after merged.
- Merges before v0.89.0, and merges after a row's 90-day poll window (`fixprpoll.go:378-381`).
- GitLab merge requests (`docs/designs/gitlab-forge.md`). GitLab rows are never marked (§4.1).
- A back-office view of `MergeNote` and the confirm fields. The Integrations row shows only the connection's
  merge state.
- Telling every author of a multi-PR task. Only the carrier's author is told, because one notice per wait is
  the operator's ask.
- Changing D-123 for any other kind.
- Undoing a write from GAOS. A person undoes it in the tracker.
