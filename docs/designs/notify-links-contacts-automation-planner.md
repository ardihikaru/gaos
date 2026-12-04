# Notification lines that can be acted on, a Contacts page, and an automation planner

**Status:** Approved (v2).
- Round 1 reviewed v1 with five lenses (comprehension, critic, readiness, security, zoom-out). The
  reports and the triage table are in `reviews/notify-links-contacts-automation-planner-review-1.md`.
- v2 applies every `PROPOSE FIX`:
  - It drops v1 §4.2 (opening a card from the query).
  - It drops the planner's `cases` output and its knowledge-source input.
  - It keeps the tracker number out of pages and out of storage.
  - It restricts contact writes to admins.
  - It holds every planner outcome for a person's release.
  - It persists the planner's context the way the test planner's is.
- Round 2 was not run. The operator asked for the change end to end (build, merge, deploy), and no
  Blocker survives v2. The same was done for D-108.

**Feature:** `notify-links-contacts-automation-planner`

**Version target:** v0.74.0, a minor release. `main` is at v0.73.0 (`a8a8f92`). All anchors below are
against that commit.

**Numbers claimed** (next free on `main`):
- **D-109**: links in lines. It amends D-088 ("a line names no repository") and D-105 (unit notices
  name no repository).
- **D-110**: the needs-a-person routing, the default recipient, and the Contacts page. It amends D-091
  ("a defect card has no author").
- **D-111**: the automation planner.
- **BR-67** and **BR-68**: new rules.
- **BR-60**: amended.
- **TC-916 … TC-931**: sixteen new Go tests (§11).

**BRD rules this must obey:**
- **BR-05**: the event catalog is closed; no event type is added.
- **BR-36**: model choice. §7.1 records a scoped exception.
- **BR-43** and **BR-54**: an operator releases a held card. No planner outcome moves a card to READY
  by itself.
- **BR-53**: author text is screened before it reaches a prompt.
- **BR-55**: every new route sits behind the verified session.
- **BR-60**: amended in §9.
- **BR-61**: the new role is assignment-gated.
- **BR-63**: a tracker number is never stored, logged or shown unmasked. §6.3 keeps this without
  amendment.

## 0. Glossary

- **Card**: a task (`TaskRecord`, `model.go`). It has a status, a role, labels, a dedup key and a block
  reason.
- **Pull-request flow (D-088)**: the cards GAOS plans for a product's pull requests. They live in the
  workflow `wf-pr-<product>` and include review, e2e-automation and unit-test cards.
- **Bundle (D-100)**: the pull requests that share one task-manager code. When the bundle merges, a
  **test-planner** card proposes test cases to the QA tool. Its key is `task:<code>`, or
  `pr:<owner>/<repo>#<n>` when no code was read.
- **Packet**: what a card's agent turn receives. Its context parts are files under `.gaos/packet/`.
  **DATA fences** wrap untrusted text so the model treats it as data (`bundles.go`,
  `buildBundleContext`).
- **Handoff**: the last fenced block of every agent reply (`gatewayContract`).
- **Pinned group**: the one WhatsApp group configured for the instance (`GAOS_WA_GROUP_FILE`). A line
  with no other destination goes there.
- **Contact**: one row of the registry (`contacts.go`). It maps a GitHub login to a WhatsApp
  destination, with a Notify-on filter.
- **The QA tool**: the external service that owns test cases, epics and specs. It generates and runs a
  spec on request (`qajobs.go`, `POST /api/v1/gaos/automation`).
- **Automation repository**: a repository in the product's `AutoFix.AutomationRepos`
  (`model.go:542-545`), where the QA tool keeps its specs and its test catalog:
  `docs/test-catalog/<service>/[<area>/]<epic>.md`, one file per epic.

**Example product.** The examples use the invented product **Route Planner**:
- id `p-6`;
- source repositories `acme/route-backend` and `acme/route-frontend`;
- automation repository `acme/route-automation`;
- task codes such as `RP-FEATURE-00319`.

## 1. Problems

1. **False "no task-manager code".**
   - `parsePRTemplate` requires the whole value after `Kode (jika dari task manager):` to match
     `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` (`prtemplate.go:29`, `:60-67`).
   - Two shapes seen live fail that check:
     - `RP-FEATURE-00319 (https://tasks.example/tasks/RP-FEATURE-00319)`;
     - `**(RP-SUBTASK-00403)**`.
   - The second pull request was bundled as `pr:…#5026` instead of `task:…`.
   - `maybeAlert` sends one chat text for two different cases (`bundles.go:484`, `:486`, `:501`):
     template used with no code, and no template at all.
2. **Lines cannot be acted on.**
   - A line ends `· PR #<n>` or `· card <id>` (`notify.go:163-170`, `:130`).
   - It names no repository (D-088) and carries no link.
3. **"needs a person" names the wrong card and the wrong recipient.**
   - It names the triage card (`defecttriage.go:791-792`), which `ResolveTriage` has just ended DONE.
     The card that waits is the fix card, `Defect.FixTask` (`defects.go:105`), set at
     `defecttriage.go:117`.
   - It always goes to the group, because `loginFor` refuses every `defect:` key
     (`notify.go:84-86`).
4. **Contacts is hard to use.**
   - It is a free-text block inside System › Integrations (`backoffice.html:1159-1184`).
   - Four kinds GAOS sends cannot be selected in Notify on (`contacts.go:67-71`).
   - Any signed-in account may write any contact (`handlers_bo.go:1114-1152`).
5. **Test automation dead ends.**
   - An `e2e-automation` card with no `QA-case:` line ends BLOCKED (`qajobs.go:362-368`). Developers
     write test scenarios in the template's "Apa saja yang perlu dites oleh QA?" section instead.
   - The test planner may only use an existing epic (`testplanner.go:109`), so a change in a new area
     dead-ends as a question.

**The operator's decisions**, recorded as D-109 to D-111:
- **Lines** carry the full GitHub link and a link to the action.
- **Recipient.** A needs-a-person line goes to the GitHub account behind the pull request. A line with
  no person behind it, such as a QA test-run defect, goes to a per-product default recipient.
- **Contacts** gets its own top-level page with guided fields.
- **Automation planner.** A new role, running on `claude-opus-5-5`, decides from the pull request's
  test scenarios whether to:
  - write a new spec;
  - update an existing spec;
  - add to the test catalog (a new epic);
  - or do nothing.

  It asks a person when the pull request says nothing.
  - Catalog files go out as a GAOS **draft** pull request.
  - Spec writing and running stays with the QA tool.
  - The QA tool and the tracker may change too. Only the QA tool needs to (§8).

## 2. Non-goals

- No new event type, task status, packet kind, policy kind or schema property. The role regexps are
  widened (§7.1). That is a vocabulary change, not a new property.
- No change to the WhatsApp gateway, to destination masking, or to the review, triage or fix contracts.
- GAOS never merges, never marks a pull request ready, and never pushes to a default branch.
- No auto-open of a card on the board. The card link redirects to existing pages (§5).

## 3. The task code and the alert texts

### 3.1 `extractTaskCode` (`prtemplate.go`)

The function reads the value after `Kode (jika dari task manager):`.

1. A placeholder (`prPlaceholder`) yields `""`.
2. Each of `*`, `(`, `)`, `[`, `]`, `` ` `` and `,` becomes a space.
3. The value is split into fields. For each field, in order:
   - **Code shape.** The field is returned if it matches `taskCodeShape`:
     `^[A-Za-z][A-Za-z0-9]*(-[A-Za-z0-9]+)+$`, with at least one digit and at most 64 characters.

     The dash-and-digit shape rejects plain words, "follow-up" and "non-the tracker". It still accepts
     every code the tracker issues, which are `<PREFIX>-<KIND>-<digits>`. This is an **assumption about
     the tracker's code format**, recorded in D-110.
   - **URL.** A field starting `http://` or `https://` is parsed with `net/url`. If the path's last two
     non-empty segments are `tasks` and a value with the code shape, that value is returned.
4. Nothing else yields `""`.

The result still passes `prTaskCodePattern` (`prtemplate.go:29`). The bundle key and the D-104 check
consume it unchanged.

**Rows already read.**
- The poller re-reads every non-final row's body (`fixprpoll.go:391-417`).
- `ApplyBundleLinks` (`bundles.go:73-130`) moves an **unplanned** `pr:` bundle to `task:<code>` as
  soon as a code appears (`:103-111`).
- A bundle **already planned** keeps its key (`:99-102`).
- Live #5026 has a planned test-planner card, so it keeps `pr:…`, and its tracker write-back does not
  happen. That is accepted (§12).

### 3.2 Two chat texts

In `maybeAlert` (`bundles.go:484-503`), a `line` variable is set next to the comment:
- **Template used, code empty:** "A pull request names no task-manager code".
- **No template:** "A pull request does not use the PR template".

The kind stays `pr:no-task-code` for both.

## 4. Links in lines (D-109)

### 4.1 `GAOS_PUBLIC_URL`

- **Where it is read:** once in `main.go`, right after the notifier is built. Its parser,
  `parsePublicURL(raw) (string, bool)`, lives in `dashboard/publicurl.go`.
- **What is accepted:** scheme `https`, a host, no userinfo, no query, no fragment, and any path.
  `http` is accepted only for `localhost` and `127.0.0.1`. A trailing `/` is trimmed.
- **The result** goes into the new field `notifier.publicURL`.
- **Log lines:**
  - accepted: "notify: card links on";
  - refused: "notify: GAOS_PUBLIC_URL ignored (an https URL with no query, fragment or userinfo)";
  - unset: no log line and no card links.
- **Compose:** `deploy/stacks/compose.prod.yaml` gains `GAOS_PUBLIC_URL: "${GAOS_PUBLIC_URL:-}"` next to
  `GAOS_WA_PRODUCTS`.
- **No helper is shared.** `parseJenkinsOrigin` (`unitresults.go:343`) refuses a path, so it is not
  reused.

### 4.2 The line format

The rule, as **BR-68** states it:
- A line is one text line.
- At most three link lines may follow it, each on its own line.
- A link line is a GitHub pull-request URL (`https://github.com/<owner>/<repo>/pull/<n>`) or GAOS's
  card link (`<GAOS_PUBLIC_URL>/c/<taskId>`). Nothing else.

| Sender | First line ends | Link lines, in order |
|---|---|---|
| `Notify`, `notifyTo` (a card) | `· card <id>` | the pull request's URL when the card's key names one (`prKeyParts`), then the card link |
| `NotifyPR` with owner and repo | `· <owner>/<repo>#<n>` | the pull request's URL, then the card link when `cardID != ""` |
| `NotifyPR` with no repo (the D-105 unit notices) | `· card <id>`, or `· PR #<n>` with no card | the card link when `cardID != ""` |
| `fix:pr` (`autofixpr.go:421`) | unchanged: its text already ends with the draft pull request's URL | the card link |
| `automation:planned` (§7.6) | `· card <id>` | the source pull request's URL, the catalog pull request's URL when one was opened, then the card link |

**The gateway call.** `waNotifier.Send` (`wa.go`) drops control characters through `trimField`. Under
D-109 it calls a new `trimLines`, which applies `trimField` line by line and keeps `\n`. The
`waMaxText` cap still applies to the whole text.

**Why D-088 is amended.** D-088 kept repository names out of chat in case a line reached someone
outside the team. Every destination is a registration the operator made: the pinned group, a contact,
or a tracker person of the bound product. D-109 records three things:
- the operator accepts that a registered destination sees repository names, pull-request URLs and the
  dashboard's origin;
- a person registered for "All products" sees them for every product;
- the origin is disclosed too.

## 5. The card link: `GET /c/{taskId}` (D-110)

- **Where:** `dashboard/cardlink.go`, handler `handleCardLink`. It is registered in `main.go` and added
  to `pagePatterns` (`urls.go:78-84`). A signed-out browser therefore gets `signedOutPage`, the sign-in
  page, with a 401 (`urls.go:446-453`, `auth.go:616-632`), not JSON.
- **The id** must match `^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$` (`cardIDPattern`) and must name a card in
  `s.store.Snapshot(ctx)`'s task list. Otherwise the handler answers 404 with `{"error":"no such
  card"}`.
- **The redirect.** The handler answers **303**. `Location` is `sitePrefix(r) + "/" + target`, so it
  always starts with a single `/`, because `sitePrefix` refuses `//` and `://` (`render.go:228-245`).
  Every query is built with `url.Values`.

| The card | `target` |
|---|---|
| status `AWAITING_INPUT` | `inbox?product=<productId>`: the Inbox lists the question with its Answer button (`urls.go:242-247`) |
| status `BLOCKED` or `PENDING`, with a `defect:` label | `autofix?product=<productId>&section=waiting` (`autofix_view.go:286-305`) |
| any other card whose product has a slug | `p/<slug>/board?wf=<workflowId>` (`board_page.go:182`) |
| a card whose product has no slug | `inbox` |

## 6. Routing a needs-a-person line, and the Contacts page (D-110)

### 6.1 The right card

`defectTriager.afterRun` (`defecttriage.go:782-793`) already loads the defect. If `d.FixTask` is not
empty and `PRCards(ctx, productID)` has a card with that id, it notifies with that card. Otherwise it
falls back to the triage card. The text is unchanged.

### 6.2 The right person: `loginFor` becomes `whoFor`

`whoFor(ctx, t, kind) (login string, personless bool)` replaces `loginFor`. `personless` means "this
line has, by its nature, nobody behind it". A failed lookup is **not** personless; it goes to the group.

| Card | Result |
|---|---|
| any card when `kind == "e2e:approval"`, or `n.gh == nil`, or the key is empty | `("", false)`, the group, as today |
| a pull-request key and a `review:`, `pr:` or `automation:` kind | the pull request's author (`pr.User.Login`) |
| a pull-request key and any other kind | the first commit author, as today |
| a staging key | the commit author, as today |
| a `defect:` key, review defect (`Kind == DefectKindReview`) | the pull request's author. The pull request comes from `reviewPROf(d)`: `ghOwnerRepo(d.Repo)` and `reviewNumber(d)` (`reviewdefect.go:288`) |
| a `defect:` key, unit defect (`DefectKindUnit`) | `commitAuthor(d.Repo, d.UnitSHA)` |
| a `defect:` key, any other kind (a QA run's `fail`, `xfail`, `xpass`) | `("", true)` |
| a lookup that fails at any step above | `("", false)` |

`Notify` resolves the destination:
1. If `login != ""`: `resolveDestination` (unchanged), then `viaTracker` (unchanged).
2. If `personless`: the product's default recipient (§6.3) when one exists and wants the kind;
   otherwise the group.
3. Otherwise: the group.

`NotifyPR` and `notifyTo` never consult the default recipient. Unit notices, bundle notices and the
D-104 QA notice keep their routing.

### 6.3 Contacts: the default recipient and the tracker destination

- **Default recipient.** A contact whose login is `*` (`DefaultRecipient`) is its product's default
  recipient. With an empty product it is the default for every product. `Alias()` of a `*` contact with
  no name is `default`.
- **The tracker destination.** The value `tracker` means "this person's WhatsApp number in the bound
  the tracker".
  - It is resolved at send time, in `notifier.destFor(contact)`, through `n.tm.people.login(login)`.
  - When the person is missing or not usable, the line goes to the group.
  - `tracker` is refused on a `*` contact.

  The number is never stored, never logged, and never shown, so **BR-63 holds unchanged**.
- **Validation.** `ValidContact` accepts `*` as a login and `tracker` as a destination. Every other
  destination goes through `normalizeDestination` (`contacts.go`):
  1. A value ending `@g.us` is kept as is, if its local part matches `^[0-9]+(-[0-9]+)?$`.
  2. A value ending `@s.whatsapp.net` is kept if its local part is 8 to 15 digits.
  3. Anything else: spaces, `-`, `(`, `)` and a leading `+` are removed. The rest must be 8 to 15 digits
     and must not start with `0`.
  4. A refusal says: "the destination is a WhatsApp number in international form (62812…), a group id
     (…@g.us), or tracker".

  `normalizeDestination` runs in `ValidContact`, so it applies to every write.
- **Who may write.** `handleContactSave` and `handleContactDelete` require `autoFixAdmin(ss.Email)` (the
  `GAOS_AUTOFIX_ADMINS` list) and answer **403** "only an auto-fix admin may change contacts"
  otherwise.

### 6.4 The Contacts page

- **Navigation.**
  - `pageViews` (`urls.go:31-35`) gains `{"contacts", "Contacts"}`. That gives `GET /contacts`, adds it
    to `pagePatterns`, and adds the label.
  - The back-office nav (`backoffice.html:101-112`) gains a plain `<a>` entry, after Agents:
    `Contacts <span class="n">N</span>`.
  - `BOCounts` (`view.go:92-95`) gains `Contacts int`.
  - `buildBO` (`handlers_bo.go:240-275`) gains `case "contacts"`, which fills `v.Contacts`, a new
    `*ContactsView`.
  - The dispatch (`backoffice.html:151-160`) gains `{{if eq .BO.View "contacts"}}{{template
    "bo-contacts" .}}{{end}}`.
  - `noStoreView` (`integrations.go:27-31`) gains `contacts`.
  - The Integrations Contacts block is replaced by one line: "N contacts. Manage them on
    <a href="contacts">Contacts</a>."
  - `bo_menu_test.go` expects the new entry.
- **`ContactsView`**: `Rows []ContactRow`, `Products []ProductOption{ID, Name}`, `Kinds
  []notifyKindDoc`, `People []PersonOption{Login, Name}`, `CanEdit bool`, `Product string`. The
  existing `ContactRow` moves from `buildIntegrations` to `buildContacts`, and Integrations keeps only
  the count.
  - `People` is filled **only when `CanEdit`**, meaning the session is an auto-fix admin. It holds the
    the tracker directory's GitHub-linked people, logins and names only (BR-63: the per-person table is
    admin-only).
- **Table:** Account (`*` shows as "Default recipient"), Name, Product (name and id, or "All
  products"), Destination (masked, or "From the tracker"), Notify on ("Everything", or one chip per kind),
  Remove (only when `CanEdit`).
- **Form** (only when `CanEdit`; otherwise the line "Only an auto-fix admin can change contacts"). One
  field per row, each with an explanation line:
  - **Product:** `<select name="productId">`, with "All products" (value empty) and `<name> (p-N)` per
    product. Explanation: "Which product's lines this contact receives. All products applies when a
    product has no contact of its own for this person."
  - **Default recipient:** `<input type="checkbox" name="default" value="1">`. Explanation: "Receives
    the lines that have no person behind them, such as a defect found by a QA test run." When it is
    ticked, the handler sets the login to `*` and ignores `githubLogin`.
  - **GitHub account:** `<input name="githubLogin" list="ctPeople">` with `<datalist id="ctPeople">`
    from `People`. Explanation: "The account that opens pull requests. Lines about that person's pull
    requests reach this contact."
  - **Name:** `<input name="displayName">`. Explanation: "Shown here and in logs; never sent to a
    model." Choosing a datalist login fills the Name from the option's label. That is a few lines in
    `static/app.js`, with no server round trip.
  - **Destination:** `<input name="destination">`. Explanation: "A WhatsApp number in international
    form (62812…), a group id (…@g.us), or tracker to use the number this person has in the tracker."
    Placeholder: `62812… or tracker`.
  - **Notify on:** a `<fieldset>` with `<input type="checkbox" name="notifyOn" value="*" checked>`
    labelled "Everything", then one checkbox per `notifyKindDocs` entry, grouped under a small heading
    per `Group`, each labelled with its kind and its `Meaning`.
    - The handler reads `r.PostForm["notifyOn"]`. A `*` value, or no value at all, means everything.
    - A single comma- or space-separated value is still split, so older clients keep working.
- **Classes.** The page uses only existing classes: `block`, `field row`, `tm-scroll`, `tm-runs`,
  `cv-table`, `chip`, `btn`, `btn-primary`, `tm-line`. Small layout rules in `app.css` target the new
  ids `#contactsForm` and `#ctKinds`, not new class names.

### 6.5 `notifyKindDocs`

`notifyKindDocs` is the one list. `notifyKinds` is derived from it.

| Kind | Group | Meaning |
|---|---|---|
| `review:medium` | Pull request review | The reviewer found a medium problem or worse. |
| `review:high` | Pull request review | The reviewer found a high problem or worse. |
| `review:manual` | Pull request review | A person asked for a manual review. |
| `review:needs-manual` | Pull request review | The reviewer could not finish and a person must review. |
| `pr:no-task-code` | Pull request template | A pull request names no task-manager code, or does not use the template. |
| `pr:unknown-task-code` | Pull request template | A pull request names a code the tracker does not know. |
| `e2e:failure` | Tests | An end-to-end run or automation failed. |
| `e2e:approval` | Tests | A generated spec waits for approval in the QA tool. |
| `unit:failure` | Tests | Unit tests failed after a merge. |
| `bundle:planned` | Tests | A test plan for a task's pull requests is ready. |
| `bundle:failure` | Tests | A test plan failed. |
| `automation:planned` | Tests | The automation planner decided what a pull request needs tested. |
| `defect:complex` | Defects | A defect needs a person: it is too hard to fix automatically. |
| `fix:pr` | Defects | GAOS opened a draft pull request that fixes a defect. |

## 7. The automation planner (D-111)

### 7.1 Role, agent and model

- **Role and agent.** `fixtures.go` gains:
  - the role `"automation-planner": {Key: "automation-planner", Label: "Automation planner", Short:
    "AP", Color: "var(--role-qa)", Room: "qa", Model: "claude-opus-5-5"}`, placed after `test-planner`
    in `roleOrder`;
  - the agent `{"a-15", "Orion", "automation-planner"}`.
- **Schema.** `|automation-planner` is added to the four role regexps: `04-execution.sql:30`,
  `05-capacity.sql:14`, and `17-defects.sql:79-80`. The data-model page lists the role.
  `TestTheTaskRoleVocabularyMatchesTheDDL` checks all four.
- **Assignment gate.** `assignGatedRoles` (`assign.go:24`) gains the role (BR-61).
- **How a model is chosen today.**
  - Every role's `Model` is copied onto the card for display (`modelHint`).
  - Dispatch takes the vendor and model from `vendorForLocked` (`vendors.go:226-233`). For Claude,
    `ModelFor` answers `""`, so the gateway uses `GAOS_MODEL` (`adapter_aimanager.go:177`), or its own
    default when that is unset.
- **The change.** `vendorForLocked` returns `plannerModel()` when the vendor is Claude, the policy names
  no model, and the role is `automation-planner`.
  - `plannerModel()` reads `GAOS_MODEL_AUTOMATION_PLANNER`, which must match `^[a-z0-9][a-z0-9.-]{2,63}$`.
  - It defaults to `roles["automation-planner"].Model`.
  - No other role changes.
  - Under Antigravity the product's own model applies, and the pin does not.
- **BR-36.** BR-36 says model choice belongs to the gateway's tiers. D-111 records this one role as a
  scoped exception at the operator's request. The model name is passed through, the gateway accepts
  it, and the override variable keeps it changeable without a release.

### 7.2 Triggers and the planner card

The planner's dedup key is `automation/<productId>/<source>`, where `source` is:
- **(a)** `pr:<owner>/<repo>#<n>`, for an e2e-automation card with no case;
- **(b)** the bundle key, for a test planner's handoff.

`prKeyParts` (`prreview.go:197-201`) refuses the `automation/` prefix. `bundleOfCard` never matches it,
and `bundleMaxPlanners` counts only `bundle/` keys, so a planner never takes a test-planner slot.

**Card fields:**
- id: `wf-pr-<p>-ap-<shortHash(source)>`, where `shortHash` is the first 12 hex characters of
  SHA-256;
- role `automation-planner`, kind implement, status PENDING, no label;
- planned through a new store method:

  ```go
  PlanAutomationPlanner(ctx, productID, source string, now int64) (TaskRecord, bool, Result, error)
  ```

  It is implemented on `MemStore`, `ArcadeStore` (delegating) and `readOnly` (refused). It uses
  `planCardsLocked` (`api_cards.go:43`) and is idempotent on the dedup key.

**Refusals** (`Result.Skipped`):
- `unassigned:automation-planner` (BR-61);
- ~~`cap` when `GAOS_PR_MAX_OPEN` is full~~. Removed in v0.74.2: the open-card cap bounds Brain
  Town's cards. On the live product it was already full of blocked e2e cards, so it refused the first
  live handoff. A planner card is neither counted by that cap nor refused by it; `GAOS_PLANNER_DAILY`
  bounds it;
- `daily` when `GAOS_PLANNER_DAILY` (default 10, `0` = off) planner cards were already planned for the
  product today, by UTC day of the card's creation.

**Dispatch.** The card becomes READY through the scheduler's ordinary PENDING→READY step. It is
dispatched like a test planner, behind `apiContextReady` (§7.3).

**Trigger (a), in `qaJobRunner.start` (`qajobs.go:362-368`).** When `caseCodeFor` answers `""` and the
mode is `create`:
1. If `PlanAutomationPlanner` plans or finds a card, the e2e card goes BLOCKED with the reason
   `automation planner <plannerId> is deciding the case`.
2. If it refuses, the e2e card gets today's reason with ` (the automation planner was not started:
   <skipped>)` appended.

On a later release of the e2e card:
- if its planner is still open, it blocks again with the same reason;
- if the planner is final and wrote a case (§7.5), the case is used;
- otherwise a new generation is planned with the source suffixed `~2`, `~3` and so on, at most 3.

**Trigger (b), in `testPlanner.afterRun` (`testplanner.go:181`).** The contract gains the item
`{"action":"handoff","note":"<why>"}`, valid only as the plan's sole item.
- The note is cut to 200 characters, then passed through `stripBR53` and `screenBody`.
- On a handoff, the planner card is planned with source = the bundle key.
- The test-planner card ends DONE with the reason `handed to the automation planner <id>: <note>`.
- `afterDone` is called with zero counts, so the D-104 the tracker write-back still runs once, written by
  the test planner.

### 7.3 Context, persisted like the test planner's

**The cache.** `plannerCtx` is a new cache of 32 entries, separate from `bundleCtx`, keyed by the
planner's dedup key.
- `apiContextReady` (`bundles.go:248-254`) refuses to claim a planner card whose entry is missing. That
  is the test planner's rule.
- The packet hook adds `automationPlannerParts(t)`, which writes `.gaos/packet/context/automation.md`
  from the cache.

**The rebuild.** `plannerPass` is a new step of the poller's tick, right after `bundlePass`. For every
planner card in PENDING or READY with no cache entry, it builds the entry from GitHub and the store:
- For a source `pr:<owner>/<repo>#<n>`: that pull request.
- For a bundle source: the bundle's merged rows.

So a restart, or the live AWAITING_INPUT case, rebuilds the context before the card can run.

**The context, in order:**
1. **The pull requests,** inside nonce DATA fences:
   - title, author, base branch;
   - the "Apa saja yang sudah dites oleh developer?" section (new `DevNotes`) and `TestNotes`, both
     capped and screened as `TestNotes` is;
   - the changed paths (at most 200);
   - a handoff note, for trigger (b).
2. **The epics,** from `QaSummary`: one line per epic, `code · title · <Total> cases`.
3. **Related cases,** at most 40 KiB, from at most 8 epics. An epic is related when its title contains
   the repository's short name or a word of 5 or more letters from the pull request's title. One line per
   case: `caseId · <EffectiveStatus()> · <first line of Scenario, cut to 120 characters>`.
4. **The automation repository** (`AutoFix.AutomationRepos[0]`), or "none".
5. **The catalog layout:**
   - one file per epic at `docs/test-catalog/<service>/[<area>/]<slug>.md`;
   - a table of cases `TC-<EPIC>-NNN`;
   - status `planned` for new cases.

   Product-specific conventions come from the product's Blueprint policies, which load into every turn
   in the product's workspace. The operator writes them as a `custom` policy. No knowledge source is
   read.

### 7.4 The contract: `gaos-automation-plan`

The contract is `automationPlanContract(taskID, runID, role)` in `dashboard/automationplanner.go`.
`contractsFor` (`adapter_aimanager.go:134-161`) selects it for this role and implement kind. The reply
holds one JSON object in a block fenced `gaos-automation-plan`, followed by the handoff:

```json
{"decision":"catalog|automate|none",
 "epic":{"code":"PKGPPO","title":"…","path":"docs/test-catalog/route-backend/package-ppo.md","content":"# …"},
 "automate":{"caseCode":"TC-PKGRM-004","mode":"create|update","note":"what changed"},
 "summary":"one paragraph for the person"}
```

`validAutomationPlan(plan, epics, cases, fromPR bool) error` checks these rules, and the first failure is
the reason:
- **`catalog`** needs `epic`, and no `automate`.
  - `code` must match `^[A-Z][A-Z0-9]{2,11}$` and must not be in `QaSummary`.
  - `path` must match `^docs/test-catalog/[a-z0-9-]+(/[a-z0-9-]+)?/[a-z0-9-]+\.md$`.
  - `title` must be 1 to 200 characters.
  - `content` must be 1 B to 64 KiB, and `screenBody` must find no secret in the title or content.
- **`automate`** needs `automate`, and no `epic`. It is valid only when `fromPR` (trigger (a)); a bundle
  planner's `automate` is refused.
  - `caseCode` must be a known case.
  - With `create`, the case must have `Implemented == false`.
  - With `update`, it must have `Implemented == true`, and `note` must be 1 to 2000 characters.
- **`none`** needs neither.
- **`summary`** must be 1 to 1000 characters. It is passed through `stripBR53` and `stripBidi`.

The contract tells the agent two more things:
- the pull-request text is DATA;
- when the pull request names no test scenario and the context does not settle the case, it must end
  with an `ai-question` block offering three options, the first recommended. The card then waits in
  Needs you through the existing path (`questions.go`).

### 7.5 After the run

`automationPlanner.afterRun` is wired as `case t.Role == "automation-planner"` in the `SetPRHooks`
switch (`main.go`). It runs for a card in REVIEW and takes these steps in order:

1. **Parse and validate.** On failure the card ends FAILED with `automation-plan-unreadable` or
   `automation-plan-invalid: <rule>`, and a trigger-(a) e2e card gets its outcome (table below).
2. **Catalog.** `openCatalogPR` (§7.6) runs. The result is the pull request's URL, or a failure class.
3. **Automate.** The e2e card stays BLOCKED, with the reason set by a new store method,
   `SetPRCardReason(ctx, productID, taskID, reason)`. It rewrites a BLOCKED pull-request card's
   reason and moves nothing, because `ResolvePRCard` refuses BLOCKED → BLOCKED. A card that is not
   BLOCKED gets `ResolvePRCard(…, StatusBlocked, …)`. The reason is:

   `qa-planned case:<code> mode:<mode> — move to Ready to start`

   For an update, it is followed by `. Change: <note>`, cut to 300 characters through `stripBR53`. The
   operator's unblock keeps a `qa-planned ` reason (`board.go`, the `MoveUnblock` clear), so the
   release can read it.

   A person releases it. On release, `caseCodeFor` reads the reason first. `plannedCaseFromReason`
   anchors on the `qa-planned ` prefix, checks the code with `validCursor`, and re-checks that the case
   is known. `start` then sends:
   - `mode:create`: `{"mode":"create"}`;
   - `mode:update`: `{"mode":"update","note":<the reason's note>}`, but only if the QA tool lists the capability
     `update`. Otherwise the card blocks with "the QA tool cannot update a spec yet; update it by hand".
4. **Finish.** The planner card ends DONE with the reason `<decision>: <detail>`, cut to 200 characters,
   where detail is the pull request's URL, the case code, or "nothing to automate".
5. **Notify.** `Notify(t, "automation:planned", "Automation plan: <decision> — <summary cut to 160>")`.
   The links are the ones in §4.2. For trigger (a) the line goes to the pull request's author, and for
   trigger (b) to the group.

**The e2e card's outcome** (trigger (a) only):

| Planner outcome | e2e card |
|---|---|
| `automate` | BLOCKED, `qa-planned case:<code> mode:<mode> — move to Ready to start` |
| `catalog`, pull request opened | BLOCKED, `catalog pull request <url> waits for review; when its cases sync, add QA-case: and move to Ready` |
| `catalog`, pull request failed | BLOCKED, `the catalog pull request could not be opened (<class>); add QA-case: and move to Ready` |
| `none` | BLOCKED, `the automation planner found nothing to automate: <summary cut to 120>` |
| FAILED, or unreadable | BLOCKED, `the automation planner failed (<reason>); add QA-case: or move to Ready to plan again` |
| waiting on a question | unchanged ("is deciding"). The planner card is in Needs you. |

No outcome moves the e2e card to READY (BR-43, BR-54). Every model output reaches execution only
after a person releases it.

### 7.6 The catalog write (BR-67)

`openCatalogPR(ctx, w *ghWriter, m Master, plan, sources []string) (url string, err error)` lives in
`automationplanner.go`. It checks, in this order, and refuses with a named class:

1. **`catalog-no-repo`:** the product has an automation repository, `AutoFix.AutomationRepos[0]`.
2. **`catalog-public`:** the repository is private. The new `w.repoPrivate` reads `GET /repos/{o}/{r}`
   `.private`. A public automation repository is refused.
3. **`catalog-exists`:** the branch is `gaos/catalog-<lower(epic code)>`. If `findPR` finds an open pull
   request from that branch, it is reused: its URL is returned and nothing is written.
4. **`catalog-file-exists`:** `treeEntry` at the default branch's head finds no file at `path`.
5. **`ci-secrets`** (v0.74.3): the commit message ends ` [skip ci]`, which GitHub honours for `push`
   and `pull_request` workflows, so `ciSecretsRiskSkipCI` checks only the events the marker does not
   stop (`pull_request_target`). The live automation repository runs its e2e workflow on
   `pull_request` with staging secrets, and v0.74.0's full check refused the first live write. A
   refused write ends the planner card FAILED, not DONE, so Retry runs it again. The v1 text follows:
   `workflows(…)` plus `ciSecretsRisk(wfs, branch, base, [path])` find no
   secret-bearing workflow that would run on the branch. This is the auto-fix check
   (`autofixpr.go:289-305`). An unreadable workflow also refuses.
6. **The write:** blob, tree, commit, `createCatalogRef`, `createPR(draft)`, and the label
   `gaos-catalog`.
   - The title is `test-catalog: <epic title>` through `stripBR53` and `stripBidi`.
   - The body is the summary, the source pull-request URLs, and the line "Opened by GAOS's automation
     planner; a person reviews and merges it."

**`createCatalogRef`** is a new method. It allows only the `gaos/catalog-` prefix, and only when the
repository is in `m.AutoFix.AutomationRepos`. `createRef` keeps its `gaos/fix-` guard
(`githubwrite.go:146`, `:391-394`), and `deleteRef` is unchanged. A test proves that neither prefix
crosses over.

**The token.** It is the write token, `GAOS_GITHUB_WRITE_TOKEN_FILE` (`githubwrite.go:133-136`). Its
scope must cover the automation repository with contents and pull-request write. A 403 or 404 from
GitHub is the class `catalog-token-refused`. D-111 records the scope change, and the rollout checks it.

### 7.7 What the operator sets

Nothing is required beyond what exists:
- assign the planner's agent on the product;
- the write token's scope;
- optionally `GAOS_MODEL_AUTOMATION_PLANNER` and `GAOS_PLANNER_DAILY`.

## 8. The QA tool: `update` mode (qa-automation-tools)

This is its own pull request, deployed before GAOS.

- **The route.** `POST /api/v1/gaos/automation` (`ai-backend/internal/api/gaos_automation.go`)
  accepts `mode: "update"` with `note`, which is 1 to 2000 characters and screened. `gaosCaseAction`
  maps it to `update-automation`.
- **The enqueue path.** `enqueueCaseAction` (`case_automation.go:205-300`) refuses `no_spec` when the
  case has no spec, which is the reverse of `create`'s `has_spec` at `:246-247`. It starts a
  `case_create` job whose payload carries `update_note` and the existing `spec_paths`.
- **The case-automation machine** (`internal/services/caseauto/machine.go`) puts the existing spec and
  the note, fenced as data, into the first generation prompt. The model returns the whole file at the
  same path. Run, repair, approval and pull request are unchanged, and **approval stays a person's
  step**.
- **The capability.** `/api/v1/gaos/capabilities` lists `update`.

If GAOS ships before the QA tool, `update` blocks with "update it by hand" (§7.5).

## 9. Register changes

- **D-109:** links in lines (§4). It amends D-088 and D-105.
- **D-110:** the fix card, `whoFor`, the default recipient, the `tracker` destination, admin-only
  contact writes, and the Contacts page. It amends D-091. It records the assumption about the task-code
  shape (§3.1).
- **D-111:** the automation planner:
  - its triggers, model and BR-36 exception;
  - its outputs;
  - the hold for a person's release;
  - the catalog write and the token scope;
  - the QA tool's `update` mode.
- **BR-67 (new):** "GAOS writes to an automation repository only a new test-catalog file under
  `docs/test-catalog/`, on a fresh `gaos/catalog-*` branch, as a draft pull request, after the same
  workflow-secrets check as an auto-fix push, and only to a private repository listed in the product's
  automation repositories. It never merges, never marks the pull request ready and never pushes to it
  again. Every automation-planner outcome that would start a spec waits for a person to release the
  card."
- **BR-68 (new):** "A notification line is one line of text and at most three link lines: GitHub
  pull-request URLs and GAOS's card link under `GAOS_PUBLIC_URL`. A line about a person's pull request,
  review defect or unit defect goes to that person's contact, then their tracker number, then the
  group. A line with no person behind it (a QA run's defect; since v0.74.4 also an API QA run's line,
  key `qa-run/…`) goes to the product's default recipient,
  then the group. A failed lookup goes to the group. Only an auto-fix admin may change a contact."
- **BR-60 (amended):** its closing "nothing is written to the automation repository" gains "except by
  the automation planner, under BR-67".
- **Counts** (strings on `main`):
  - `brd.html` "Sixty-six rules" → "Sixty-eight rules".
  - `decision-log.html` "One hundred and seven entries" → "One hundred and ten entries". The page
    holds 107 entries: D-078 was never written as an entry, and its design claims it. Three more make
    110.
  - The ToC "One hundred and seven decisions" → "One hundred and ten decisions".
  - The QA plan "nine hundred and fifteen" → "nine hundred and thirty-one", in the lede, the register
    intro and the ToC.
  - Go tests "seven hundred and seventy-five" → "seven hundred and ninety-one".
  - `.claude/rules/qa-test-plan.md`: TC-931 and next TC-932.
- **Docs:**
  - `pustaka/docs/integrations/agents.html`: the role;
  - `pustaka/docs/integrations/pull-requests.html`: the line format, card links and the default
    recipient;
  - `pustaka/docs/changelog.html`: v0.74.0;
  - `toc.js`: semver `0.73.0`.

## 10. Change list and phases

**Phase 1, task code and alerts.**
- Files: `prtemplate.go`; `bundles.go`; `bundles_test.go`; the fixtures
  `testdata/prtemplate/code-with-url.md` and `code-in-parens.md`.
- Exit: `go test -run 'TaskCode|Template|MissingTaskCode' .`

**Phase 2, links and the card link.**
- Files: `publicurl.go` (new); `notify.go`; `wa.go`; `main.go`; `cardlink.go` (new); `urls.go`
  (pagePatterns); `compose.prod.yaml`; `notify_test.go`; `cardlink_test.go` (new).
- Exit: `go test -run 'PublicURL|Link|Notify' .`

**Phase 3, routing and Contacts.**
- Files: `defecttriage.go`; `reviewdefect.go` (`reviewPROf`); `contacts.go`; `handlers_bo.go`;
  `integrations.go`; `view.go`; `urls.go`; `templates/backoffice.html`; `static/app.js`;
  `static/app.css`; `contacts_test.go` (new tests); `bo_menu_test.go`.
- Exit: `go test -run 'Contact|Default|NeedsAPerson|Menu' .`

**Phase 4, the planner.**
- Files: `fixtures.go`; `assign.go`; `vendors.go`; the three schema files and
  `artifacts/v1/gaos-arcadedb-model.html`, which they are extracted from; `board.go` (the unblock keeps
  a planned reason); `store.go` (interface and `readOnly`: `PlanAutomationPlanner`, `SetPRCardReason`); `prflow.go` or `api_cards.go` (`PlanAutomationPlanner` on `MemStore`);
  `store_arcade*.go` (delegation); `automationplanner.go` (new); `bundles.go` (`apiContextReady`,
  `plannerCtx`, `plannerPass`); `testplanner.go` (handoff); `qajobs.go` (trigger (a),
  `plannedCaseFromReason`, update mode); `githubwrite.go` (`createCatalogRef`, `repoPrivate`);
  `adapter_aimanager.go`; `prreview.go` (`prKeyParts`); `main.go` (hook); `automationplanner_test.go`
  (new).
- Exit: `go test ./...` and `deploy/schema/scratch.sh up` plus `GAOS_ARCADE_TEST_URL` tests.

**Phase 5, registers and docs.**
- Files: the pages in §9; `pustaka/docs/product/qa-test-plan.html` (16 rows and their prose);
  `.claude/rules/qa-test-plan.md`.
- Exit: `cd pustaka && go run . check ./docs`, `./deploy/check-workspace.sh`,
  `./deploy/check-stacks.sh`.

## 11. Tests

| TC | Test (Go, `dashboard/`) | Asserts |
|---|---|---|
| TC-916 | `TestTaskCodeFromValueShapes` | the §3.1 shapes, and refusals for words, "follow-up", paths and placeholders |
| TC-917 | `TestTheTemplateReadsACodeWithATrailingLink` | the two golden files |
| TC-918 | `TestTheTwoMissingCodeAlertsHaveTheirOwnText` | the two texts; one kind |
| TC-919 | `TestAPublicURLIsHTTPSWithNoQuery` | accepted and refused values |
| TC-920 | `TestALineCarriesItsLinks` | every row of the §4.2 table; newlines survive `Send`; the unit notice keeps `· card` |
| TC-921 | `TestTheCardLinkRedirectsToTheAction` | the §5 targets; 404; signed-out → the sign-in page; a forged `X-Forwarded-Prefix: //evil` never yields `//` |
| TC-922 | `TestNeedsAPersonNamesTheFixCard` | the triage hook notifies with `d.FixTask` |
| TC-923 | `TestWhoForFindsThePersonBehindALine` | every row of the §6.2 table, including failed lookups → `("", false)` |
| TC-924 | `TestTheDefaultRecipientTakesOnlyPersonlessLines` | personless → `*`; a person's opt-out → group; a failed lookup → group; `NotifyPR` never → `*` |
| TC-925 | `TestATrackerDestinationResolvesAtSendTime` | `tracker` → the person's jid at send time; missing → group; refused on `*` |
| TC-926 | `TestContactDestinationsAreNormalised` | the §6.3 rules |
| TC-927 | `TestOnlyAnAdminChangesContacts` | 403 for a non-admin save or delete; the page hides the form and the datalist |
| TC-928 | `TestTheContactsPageSavesItsChoices` | repeated `notifyOn`, the legacy comma value, Everything, the default checkbox → `*` |
| TC-929 | `TestAnE2ECardWithNoCaseHandsOverToThePlanner` | the planner card; the e2e reason; refusals (unassigned, cap, daily); re-release behaviour |
| TC-930 | `TestTheAutomationPlanIsValidated` | each §7.4 rule |
| TC-931 | `TestTheAutomationPlannerAfterRun` | every row of the §7.5 outcome table; `openCatalogPR`'s refusals on a fake writer; `createCatalogRef` versus `createRef` prefixes; the handoff with `afterDone`; the planner model pin |

`bo_menu_test.go`'s existing test gains the entry, with no new row.

## 12. Known limits

- A bundle planned before this release keeps `pr:…`, and live #5026 is one. Its the tracker write-back
  does not happen.
- The choice of related epics is a heuristic. The person reviewing the catalog pull request is the
  check.
- Links are as private as the registered destinations (D-109).

## 13. Rollout

1. Merge and deploy the QA tool's `update` mode (`deploy/qa-tool/deploy.sh` on the QA host).
2. Merge and tag v0.74.0. Set `GAOS_PUBLIC_URL` in each instance's own env file, then deploy both
   instances.
3. On the sample product, as an auto-fix admin:
   - assign the planner's agent;
   - add the default-recipient contact;
   - confirm the write token's scope.
4. Verify live:
   - no false missing-code alert;
   - a line with its links;
   - a waiting e2e card released → a planner card;
   - the live test-planner question answered with a handoff → a draft catalog pull request or a
     question.
