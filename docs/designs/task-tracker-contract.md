# The task-tracker contract: any private tracker, bound per product

> **Status:** Approved (revision 3, the operator, 2026-12-04)
> **Author:** the GAOS team
> **Reviews:**
> - Round 1 (revision 1): `docs/designs/reviews/task-tracker-contract-review-1.md` (comprehension, zoom-out,
>   critic, readiness) and `task-tracker-contract-security-review-1.md`.
> - Round 2 (revision 2): `task-tracker-contract-review-2.md` (critic, readiness) and
>   `task-tracker-contract-security-review-2.md`.
>
> The triage tables are at the end of each review file.
> **Supersedes:** the client and the binding of D-104 (`docs/designs/gaos-third-party-tracker.md`). Its four
> uses (§5 there) stay; their wiring changes.
> **Operator decisions (2026-12-04), recorded here and in D-118:**
> 1. GAOS publishes the contract, and trackers implement it on their side.
> 2. The private name and internals are removed from the repository.
> 3. The connection is per product.
>
> **Numbering:** the approved `docs/designs/gitlab-forge.md` reserves D-113…D-117, BR-70…BR-72 and
> TC-954…TC-1003 (`:3-4`, `:906-911`). This design takes **D-118, BR-73, OQ-46 and TC-1004…TC-1024**. Its
> release version is the next minor on `main` when it merges. gitlab-forge's version table is not edited here.
> §16 lists the overlap.
> **Baseline:** `main` at `25a0467` (v0.75.1). Paths are relative to the repo root. The `file:line` anchors are
> taken at the baseline and are re-derived at implementation time if gitlab-forge lands first (§16).
> **Naming.** GAOS is open source (D-085). The one tracker bound today is the operator's own private product,
> called **"the operator's tracker"** here. Its name appears only inside today's paths and identifiers, because
> those are the anchors a reviewer must check. Phase D (§12) rewrites them to the new paths, so this document
> passes its own guard (§9).

## 0. Terms

- **Bundle.** The pull requests that belong to one task: those naming the same task code, plus those linked to
  them (D-100, `docs/designs/gaos-external-tasks-and-pr-bundles.md`). Its key is stored on each member row as
  `PullRequest.bundleKey`.
- **Planned.** A bundle that has a test-planner card. Its card key is `bundle/<product>/<bundleKey>:test-planner`
  (`dashboard/bundles.go:44-46`; `bundlePrefix` is defined at `dashboard/api_cards.go:156`). A planned bundle is
  final (`bundlePlannedLocked`, `bundles.go:56-58`).
- **Auto-fix admin.** An account listed in `GAOS_AUTOFIX_ADMINS` (`dashboard/handlers_autofix.go:18-38`).
- **Validation cache.** The LRU of task-code lookups (`dashboard/tasktracker.go:640-708`).
- **People directory.** One tracker's people, held in memory (`tasktracker.go:488-636`). It is **stale** when its
  last refresh failed but it still holds an older list (`dashboard/integrations.go:400`).
- **Profile folder.** One connection's folder on disk (§4.1). "Directory" alone is not used in this document.
- **Event catalog.** The closed list of event types (BR-05). This change adds none.

## 1. Problem

D-104 made a third-party task tracker a per-product setting, but only half of it is per-product.

1. **GAOS speaks the operator's tracker's private API.** `dashboard/tasktracker.go:434`, `:463` and `:482` call that
   tracker's own gRPC services by name. `:448-449` and `:475` decode its private protobuf field numbers. Any other
   tracker would have to copy that product's API exactly.
2. **The connection is set once for the whole instance,** through three environment variables
   (`tasktracker.go:134-181`). One instance reaches one tracker with one account.
3. **Only one product per instance can be bound.** `SetThirdParty` refuses a second enabled binding of a kind
   with 409 (`dashboard/thirdparty.go:61-70`).
4. **A private product is named in a public repository.** The name appears on 693 lines of 68 tracked files
   (`git grep -ic` on the baseline; §9 gives the split). Some of those lines are stored values and some are public
   output:
   - the bundle key prefix (`bundles.go:104`);
   - the marker of the comment GAOS writes on the tracker's task (`dashboard/testplanner.go:382`);
   - the alias stored in `ContactNotified` events (`dashboard/notify.go:75`, `testplanner.go:338`);
   - the public PR comment of the unknown-code alert (`bundles.go:546`).

   D-085 forbids naming one operator's private instance in a tracked file. That rule has never been applied to
   the tracker.

## 2. What changes

- **A contract.** GAOS publishes a small gRPC contract, `gaos.tasktracker.v1.TaskTracker`, with three methods
  (§3). Any tracker that implements it can be connected, and GAOS's client speaks only that contract.
- **Profiles.** A connection becomes a **profile folder** that the deployer installs (§4). It holds the endpoint,
  the pinned certificate, the credential, and the GAOS products and tracker codes it may serve.
- **Bindings.** A product's binding names a profile and the tracker's product code (§5). Any number of products
  can be bound.
- **No private name.** Every tracked mention of the operator's tracker is removed (§9).
- **The reference implementation.** The operator's tracker implements the contract in its own repository (§10).

## 3. The contract (`pustaka/docs/downloads/task-tracker-v1.proto`)

### 3.1 The file

The contract is one proto3 file, published by the docs site. The `downloads/` folder already publishes
`gaos-external-tasks-api.md`. GAOS does not compile the proto: the dashboard is stdlib-only (`dashboard/go.mod`)
and keeps its hand-written codec (`dashboard/protowire.go`). TC-1004 holds that codec to the file.

```proto
syntax = "proto3";

package gaos.tasktracker.v1;

// TaskTracker is what GAOS calls on a task tracker. Unary calls only.
service TaskTracker {
  // ListPeople returns ACTIVE people only, in a stable order (by id), one page at a time.
  rpc ListPeople(ListPeopleRequest) returns (ListPeopleResponse);
  // GetTask answers NOT_FOUND for a missing or out-of-scope task; never OK without a task.
  rpc GetTask(GetTaskRequest) returns (GetTaskResponse);
  rpc AddComment(AddCommentRequest) returns (AddCommentResponse);
}

message ListPeopleRequest {
  int32 page = 1;       // from 1
  int32 page_size = 2;  // GAOS sends 100; a tracker honours any value up to 100
}

message Person {
  string id = 1;             // the tracker's stable id
  string username = 2;
  string display_name = 3;
  string role = 4;           // free text, shown to GAOS admins only
  string github_login = 5;
  bool github_verified = 6;  // the tracker checked that the login belongs to the person
  string whatsapp = 7;       // international digits, no "+"; "" when none
  bool whatsapp_active = 8;  // the person agreed to receive messages
  reserved 9 to 19;          // for logins on other forges (docs/designs/gitlab-forge.md)
}

message ListPeopleResponse {
  repeated Person people = 1;
  int32 total = 2;           // how many active people the pages hold in all
}

message GetTaskRequest {
  string task_code = 1;      // exactly as written in the pull request; case-sensitive
}

enum TaskState {
  TASK_STATE_UNSPECIFIED = 0;
  TASK_STATE_ACTIVE = 1;     // open, in progress or finished: anything not archived or deleted
  TASK_STATE_ARCHIVED = 2;
  TASK_STATE_DELETED = 3;
}

message Task {
  string code = 1;
  string product_code = 2;   // the tracker's product; compared exactly, case-sensitive
  TaskState state = 3;
  string qa_person_id = 4;   // a Person.id, "" when none
}

message GetTaskResponse {
  Task task = 1;
}

message AddCommentRequest {
  string task_code = 1;
  string text = 2;           // at most 1500 characters (Unicode code points)
}

message AddCommentResponse {}
```

### 3.2 The rules a tracker must follow

| Topic | Rule |
|---|---|
| Transport | gRPC over HTTP/2, TLS 1.3, with a certificate GAOS pins. Plaintext is used only towards a loopback address: in tests, or through a local tunnel. |
| Credential | HTTP Basic, `authorization: Basic base64(client-id:secret)`, on every call. |
| Scope | The credential sees only the tracker products it is granted. A task outside them answers `NOT_FOUND`, exactly as a missing one does, so the tracker's answer never reveals that a task exists. GAOS's own alert reveals it, for the bound product only (§6.4). |
| Status codes | `OK`. `NOT_FOUND`: no such task, or out of scope. `UNAUTHENTICATED` or `PERMISSION_DENIED`: the credential is refused. `RESOURCE_EXHAUSTED`: **stop calling**, for either a lock-out after failed logins or a rate limit. `INVALID_ARGUMENT`: a malformed request. Any other code means unavailable. |
| Answers | One uncompressed message per call, at most 1 MiB. `GetTask` never answers `OK` without a `task`. |
| Paging | GAOS reads at most 20 pages of 100 (2,000 people). |
| Comment | At most 1500 characters. GAOS writes at most one comment per finished bundle. |
| Evolution | v1 may gain new fields, never new enum values. A change that needs a new enum value is v2. |
| Trust | A bound tracker is GAOS's **authority** on two things: which person a GitHub login belongs to (`github_verified`), and where that person's WhatsApp messages go. Bind only the operator's own tracker, or one it has vetted. GAOS sends the tracker task codes, and in the write-back the URLs of merged pull requests, including those of private repositories. |

**GAOS's classes.** The auth classes are D-104's, unchanged. Code 8 stays latched, because the reference tracker
uses it to block a peer after failed logins (D-104 security review, SEC-7). Its blast radius is one connection: the
breaker belongs to the connection (§6.2), so only the products bound to that connection pause (§17).

| Answer | Class | Breaker |
|---|---|---|
| code 0, a usable message | ok | resets |
| code 5 | not found | resets |
| code 3 | invalid | resets; never retried |
| code 0, but no `task`, or `state` is `UNSPECIFIED` or outside the enum | **unchecked** | resets |
| code 7, 8 or 16 | auth | latched until the credential file changes, or for 1 hour |
| any other code, a transport failure, a deadline, a malformed frame | unavailable | 3 in a row open it for 1 minute, doubling up to 30 |

**The "unchecked" class.**

- **Where it is decided.** `record` runs inside `call` before decoding (`tasktracker.go:322-323`), so it sees a
  success. `getTask` then decodes and returns `errTrackerUnchecked`.
- **How it is cached.** `check` stores it as `Result: "unchecked"` for 5 minutes, not the 30 that a known result
  gets. It sends no alert and leads to no write-back.
- **How it is shown.** Each connection counts its unchecked answers. When the last 10 lookups on a connection were
  all unchecked, the chip shows **Degraded** (§8), so a tracker that never sets `state` is visible rather than
  silent.
- **The log class.** `trackerErrorClass` reports it as `unchecked`.

## 4. Connection profiles

### 4.1 Layout

`GAOS_TRACKERS_DIR` names the folder that holds the profiles. If it is empty or unset, no tracker is reachable. If
it names a folder that does not exist, no tracker is reachable either, and one line is logged.

- **Names.** Each sub-folder whose name matches `^[a-z0-9][a-z0-9-]{0,31}$` is one profile. Anything else is
  skipped and logged once.
- **Links.** A sub-folder that is a symbolic link is refused.
- **No cap.** There is no limit on the number of profiles.
- **Neutral names.** A profile's name is shown on Integrations, logged and stored in an event, so it must be
  neutral. The tutorial and the runbook say so (SEC-6, round 2).

| File | Content |
|---|---|
| `endpoint` | One line, `ip:port`. The IP is a literal, never a host name, as today (`tasktracker.go:139-148`). |
| `ca.pem` | A PEM certificate. It is the **only** root trusted, and the server name checked is the IP. It is required unless the IP is loopback, as today (`:149-165`). |
| `credentials` | One line, `client-id:secret`. An empty file at start-up means the profile is **off**. |
| `products` | One line per GAOS product that may use this profile, as `<product-id> <tracker-code>` or `<product-id> *`. `*` allows any code. `#` starts a comment. The file is required; an empty one allows nothing. |

**The file rules:**

- All four files are read by one reader that opens with `O_NOFOLLOW`, then checks type and mode on the open file
  descriptor. A link is refused, and there is no window between the check and the read.
- Every file is mode 600, as `prod.api-clients` requires today (`deploy/check-stacks.sh:229-243`).
- The profile folder is mode 700.
- The credential is reloaded through the same reader, so the credential reload refuses links too.

**States.** A profile is **installed** when its folder is loaded, whatever its state.

| State | When |
|---|---|
| `on` | every file is valid and `credentials` holds a line |
| `off` | `credentials` was empty at start-up |
| `unusable: <reason>` | a file is missing, malformed, a link, or has the wrong mode. The reason names the file and the rule, never the file's content. |

**What needs a restart.**

- Profiles are read once, at start-up. Adding a profile, removing one, or editing `endpoint`, `ca.pem` or `products`
  needs a restart.
- A rewritten `credentials` on an `on` profile is picked up without a restart, but only through the auth latch, as
  today (`authClearLocked`, `tasktracker.go:254-267`).
- A profile that started `off` has no client and needs a restart.
- Emptying `credentials` on a live profile does nothing until a restart. The live off switch is disabling the
  binding.

### 4.2 Why a profile and not fields on the binding

The operator chose a per-product connection (decision 3). Even so, the endpoint and the file references are **not**
stored on the binding, because any auto-fix admin can edit the binding from the back office
(`dashboard/handlers_thirdparty.go:17`).

- **An endpoint on the binding** would let an admin point a product at any reachable host and receive the
  credential in the `authorization` header. That is credential exfiltration and server-side request forgery.
- **A file path on the binding** would let an admin send any file the container can read as a Basic credential.
- **An unrestricted profile** would let an admin bind product B to the credential or tracker product meant for
  product A. B's public PR authors could then probe A's tracker product, and B's write-backs would land on A's tasks.
  The `products` file closes this: the deployer pins each GAOS product to its tracker code (or `*`).

The deployer, who already controls every secret file (`deploy/stacks/*.pr-*`), installs the profiles. The back
office only chooses among them.

Two profiles pointing at the same tracker and credential can bypass the (connection, product code) rule in §5.2.
Preventing that is the deployer's responsibility, and the tutorial says so.

### 4.3 Deployment

| File | Change |
|---|---|
| `deploy/ensure-trackers-dir.sh` (**new**, executable) | Takes one argument, a path. **Absent:** creates it with mode 700, prints `ok "created <path> (mode 700, empty: no tracker)"` and exits 0. **A directory:** prints `ok "<path> is a directory"` and exits 0. **Anything else:** prints `bad "<path> must be a directory"` and exits 1. It uses the `ok`/`bad` helpers the other deploy scripts define. |
| `deploy/rebuild-restart.sh` | Removes the two old files from the required list (`:234`) and rewords `:228-229`. After `:242` it runs `deploy/ensure-trackers-dir.sh deploy/stacks/prod.pr-trackers` when the env is prod, and exits on failure. The link loop (`:257`) already covers `*.pr-*`. |
| `deploy/check-stacks.sh` | In the `*.pr-*` loop (`:295-306`), `prod.pr-trackers` gets its own branch before the regular-file rule, shaped like the `prod.api-clients` branch (`:229-243`). It must be a directory (`bad "$f is not a directory (the task-tracker profiles live in it)"`) with mode 700 (`stat -L -c %a`, `bad "$f is mode <m>, want 700"`), and every file in it must be mode 600 (`find -L "$f/" -type f ! -perm 600`, `bad "$f holds <n> file(s) that are not mode 600"`). It then prints `ok "prod.pr-trackers is a mode-700 directory of mode-600 files"`. Every other `*.pr-*` keeps the regular-file rule. The D-104 checks (`:333-336`) are replaced by `has $PROD 'prod.pr-trackers:/run/secrets/trackers:ro' "prod mounts the task-tracker profiles read-only"` and `has $PROD 'GAOS_TRACKERS_DIR: "/run/secrets/trackers"' "prod passes GAOS_TRACKERS_DIR"`. There is no negative check on the old names (§9). |
| `deploy/stacks/compose.prod.yaml` | `:215-221` become a comment and `GAOS_TRACKERS_DIR: "/run/secrets/trackers"`. `:245-246` become `./prod.pr-trackers:/run/secrets/trackers:ro`. |
| `.gitignore` | No change. `deploy/stacks/*.pr-*` (`:17`) matches the folder. |
| `.claude/settings.json` | The deny-list (`:3-9`) gains `Read(**/deploy/stacks/prod.*)` and `Read(**/deploy/stacks/prod.*/**)`. Today it covers `*.bo-*`, `*.api-*`, `*.aim-*`, `*.env` and `deploy/local/**`. The new entries cover every prod secret class (`*.pr-*`, `*.bt-*`, `*.traffic-*`, and the profiles). A shell tool is not bound by a `Read` rule; that stays OQ-45. |
| `deploy/check-workspace.sh` | A new assertion: `.claude/settings.json` holds both new deny entries (`ok "the deny-list covers deploy/stacks/prod.*"`, or `bad "the deny-list does not cover deploy/stacks/prod.*"`). |

## 5. The binding

### 5.1 Data

```go
type ThirdPartyLink struct {
	Kind        string `json:"kind"`        // closed set: "task-tracker"
	Enabled     bool   `json:"enabled"`
	Connection  string `json:"connection"`  // a profile name; may be "" when disabled
	ProductCode string `json:"productCode"` // pattern unchanged (thirdparty.go:30)
}

const ThirdPartyTaskTracker = "task-tracker"
```

**Storage does not change.** `props["thirdParty"]` holds the JSON list (`dashboard/store_arcade.go:978-982`), read
back at `:1665` and `:1728`.

- An entry of a kind outside the closed set is ignored when read (`thirdparty.go:36-43`). The next save on that
  product drops it.
- An entry with an empty `connection` is not enabled.

### 5.2 Saving it

`POST /products/{id}/third-party` takes `kind`, `enabled`, `connection` and `productCode`.

**The handler** (`dashboard/handlers_thirdparty.go`) keeps its gate (`:11-20`). When `enabled` is set, it answers
422, before calling the store, in three cases:

- the connection does not match `^[a-z0-9][a-z0-9-]{0,31}$`: `the connection name is 1 to 32 of a-z 0-9 - and starts with a letter or a digit`;
- the profile is not installed: `no connection named <name> is installed`;
- the profile's `products` file does not allow this product with this code: `connection <name> does not allow product <id> with code <CODE>`.

A **disabled** save checks nothing about the connection and may carry `connection=""`. Profiles never change while
the process runs, so these checks need no store lock, and **the Store signature does not change**. With no link
(`s.tracker == nil`, as in tests without one), no profile is installed.

**`SetThirdParty`** (`thirdparty.go:46`) changes as follows:

1. It validates the kind and the product code (422).
2. **The conflict rule.** It was one enabled product per kind (`:61-70`). Now it is one enabled binding per
   **(connection, product code)** pair, with the product code compared case-insensitively. A second product enabling
   the same pair gets 409 naming the holder.
3. It drops every entry of a kind outside the closed set, then replaces the entry of this kind.
4. The event is still `ThirdPartyConfigured`, with the reason
   `kind=task-tracker enabled=<b> connection=<name> code=<CODE>`. The event catalog does not change.

**After a save,** the handler clears the validation cache and wakes every profile's people directory (`:37-40`).

## 6. The client and the uses

### 6.1 Every file

| Path | Action | What |
|---|---|---|
| the former tracker file in `dashboard/` | `git mv` → `dashboard/tasktracker.go` | The profile loader (§4.1), the client (§6.2), the link (§6.3). |
| the former tracker test files in `dashboard/` | `git mv` → `tasktracker_test.go`, `tasktracker_flow_test.go` | Rewritten against a fake contract server (h2c on loopback, as today). |
| `dashboard/protowire.go` | modify | Header comment only (`:3`, `:6`). |
| `dashboard/thirdparty.go` | modify | §5. |
| `dashboard/handlers_thirdparty.go` | modify | §5.2. |
| `dashboard/main.go` | modify | Field `:114-115` (`tracker *trackerLink`). Wiring `:437-447`: `profiles := loadTrackerProfiles(os.Getenv("GAOS_TRACKERS_DIR"), log.Printf)` and `tr := newTrackerLink(store, profiles)`. It starts `go c.people.Run(ctx)` for each profile with a client, and logs one line per profile: `tracker: <name> on (<ip:port>)`, `… off (<why>)` or `… unusable (<why>)`; with no profiles, `tracker: no connections (<reason>)`. `:449`, `:450`, `:516` and `:521` pass `tr`. The bundle migration (§7) runs beside `BackfillReviewRows` (`:462`). An error there is logged as `bundles: the key migration failed: <class>` and start-up continues; the next start retries. |
| `dashboard/fixprpoll.go` | modify | Field `:126-127`. |
| `dashboard/bundles.go` | modify | `:104` uses prefix `task:`. `:286` uses the key rule (§6.4). The alert text at `:519-558`. New `MemStore.MigrateBundleKeys` (§7). |
| `dashboard/testplanner.go` | modify | `:163-165`, `:236`, `:311-391` (§6.4). |
| `dashboard/notify.go` | modify | `:32-34`, `:57-78`, `:187-208` (§6.4). `destFor` validates the destination (§7). |
| `dashboard/contacts.go` | modify | `:78`, `:144-145`, `:159`, `:167`, `:317-319` (`DestTracker = "tracker"`). |
| `dashboard/contacts_view.go` | modify | `:11`, `:17`, `:32-33` (`FromTracker`), `:40-45` (the datalist, §8). |
| `dashboard/view.go` | modify | `:261`, `:277`, `:299-301`, `:334-336`, `:545-570` (`TrackerRow`, `TrackerConnRow`, `TrackerPersonRow`, `TrackerBindRow`). |
| `dashboard/integrations.go` | modify | `:209`, `:304-314`, `:366-419` (§8). |
| `dashboard/prtemplate.go` | modify | `:16`, `:125` (`FromTracker`). |
| `dashboard/traffic.go` | modify | `:73` label `task-tracker`, display "Task tracker"; also `:213`, `:301-302`, `:320-326`. |
| `dashboard/traffic_view.go` | modify | `:51-54`, `:708`, `:720`, `:729`. |
| `dashboard/store.go` | modify | Add `MigrateBundleKeys(ctx) (int, Result, error)` to `Store` beside `:211`, and its `readOnly` refusal beside `:568`. |
| `dashboard/store_arcade.go` | modify | `ArcadeStore.MigrateBundleKeys` through `s.mutate`, like `:587-588`. |
| `dashboard/templates/backoffice.html` | modify | `:1116-1160` (§8); `:1835-1852` and `:1890-1891` (Contacts). |
| `dashboard/static/app.js` | modify | `:106`, `:124`. |
| `dashboard/thirdparty_test.go`, `assign_test.go`, `automationplanner_test.go`, `bundles_test.go`, `contacts_page_test.go`, `events_test.go`, `integrations_test.go`, `notify_links_test.go`, `store_conformance_test.go`, `traffic_test.go`, `traffic_view_test.go` | modify | Renames and the new cases (§11). These are exactly the 11 test files besides the two moved ones. |

**What gets renamed.** Go identifiers that came from the former tracker file, or carried the private name's two-letter
abbreviation, are renamed to `tracker*`, `tr*`, `errTracker*`, `TrackerChip` and `p.Tracker`.
The CSS classes `.tm-chip`, `.tm-line`, `.tm-runs` and `.tm-scroll` (`static/app.css:1663` and others) are a
different abbreviation ("timing") and are **not** renamed.

### 6.2 The client

D-104's behaviour stays (`tasktracker.go:205-412`): the transport, the one-frame rule, the 1 MiB cap, the deadlines
(3 s on the poll path, 10 s otherwise), the dial guard, TLS, the breaker and the traffic record. What changes:

1. **Paths:** `/gaos.tasktracker.v1.TaskTracker/ListPeople`, `/GetTask` and `/AddComment`.
2. **Field numbers:** named constants with §3.1's numbers, such as `fPersonWhatsApp = 7`. They live in
   `tasktracker.go`, and TC-1004 checks them against the proto.
3. **ListPeople:** the request sends `page` and `page_size` only. `refresh` drops its `!p.Active` filter
   (`tasktracker.go:530`), because the contract returns active people only. **Capped** means 20 pages were read while
   the people read are still fewer than `total`.
4. **The "unchecked" class** (§3.2).

There is one client per profile, and the breaker belongs to that client.

### 6.3 The link

```go
type trackerLink struct {
	st     Store
	conns  map[string]*trackerConn // by profile name; loaded once
	checks *taskChecks             // key connection|lower(productCode)|code
	now    func() time.Time
}

type trackerConn struct {
	name      string
	cfg       trackerConfig     // ip, port, pool, plain, credential path, state
	products  map[string]string // GAOS product id → tracker code, or "*"
	cl        *trackerClient    // nil unless the state is "on"
	people    *trackerPeople    // refreshes while an enabled binding names this profile
	unchecked *ring             // the last 10 lookups: unchecked or not
}
```

**`ready(m Master) (ThirdPartyLink, *trackerConn, bool)`** replaces `trackerLink.ready` (`tasktracker.go:755-764`).
It holds only when all of these are true:

- the product has an enabled `task-tracker` binding;
- the binding's profile is installed and has a client;
- the profile's `products` file allows this product and code;
- the profile's breaker is closed;
- the product is in `GAOS_PR_TEMPLATE_PRODUCTS`.

**`check(ctx, c *trackerConn, b ThirdPartyLink, code string, fresh bool) (taskCheck, error)`** replaces
`tasktracker.go:768-795`. It works the same way, but on `c.cl`.

**People directories.** Each profile's people directory runs its own loop (`Run`, `:575-593`). It refreshes only
while some product has an enabled binding naming that profile; that check replaces `anyBinding` (`:735-751`). A
product reaches only the people of its own profile.

### 6.4 The four uses

**The task code of a bundle is read from its key.**

- For a key that does not start with `pr:`, the code is everything after the first `:`. Task codes never contain
  `:` (`prtemplate.go:31`).
- A `pr:` bundle has no code, and gets no tracker uses, as today (`testplanner.go:317-319`).
- This rule replaces `testplanner.go:236`, `:317` and `bundles.go:286`.
- It also covers planned bundles still under the old prefix. A PR author editing a row's code after planning
  cannot redirect the write-back, because a planned key is final (round 2, SEC-1).

| Use | Where today | Change |
|---|---|---|
| Task-code validation | `maybeAlertUnknown`, `bundles.go:519-558` | Uses §6.3's `ready` and `check`. The PR comment becomes `GAOS: the task code <code> is not an open task of this product in the task tracker. Check "Kode (jika dari task manager)".` The notice becomes `A pull request names a task code the task tracker does not know`. A code is unknown on `NOT_FOUND`, on `ARCHIVED` or `DELETED`, or when `product_code` differs from the binding's (`:787-789`). The comment deliberately tells the PR author whether a code is an open task of the bound product (D-104 SEC-13, accepted). |
| `bundle:planned` | `afterDone`, `testplanner.go:315-346` | The code comes from the key, as above. The QA is `qa_person_id`, looked up in the bound profile's people directory. The alias is `ext:` + `sanitizeIDPart(username)`. |
| Login routing | `viaTracker` and `destFor`, `notify.go:60-78`, `:190-208` | Renamed `viaTracker`. It reads the bound profile's people directory. The alias is `ext:` + `sanitizeIDPart(username)`. |
| Write-back | `afterDone` and `trackerWriteBack`, `testplanner.go:342-391` | Renamed `trackerWriteBack`. The text is unchanged, except that the marker carries the new key. The 1500-character cap is the contract's. |

## 7. Stored names and their migration

| Value | Before | After | Where it lives |
|---|---|---|---|
| Binding kind | the private name | `task-tracker` | `Product.thirdParty` |
| Bundle key prefix | the private name + `:` | `task:` | `PullRequest.bundleKey`, the card key, and the QA tool's `caseProposalIn.BundleKey` (`testplanner.go:142`, `:284`) |
| Contact destination "this person's number in the tracker" | the private name (`contacts.go:319`) | `tracker` | `Contact.destination` |
| Notice alias | the private name's abbreviation + `:<username>` | `ext:<username>` | `ContactNotified` events |
| Traffic label | the private name | `task-tracker` | the Redis stream `out:<label>` (`traffic.go:323`) |

### Bundle keys: a start-up migration that names no private word

`MigrateBundleKeys` runs at every start, beside `BackfillReviewRows`. For each product it finds the unplanned keys
whose prefix is neither `pr:` nor `task:` (a prefix GAOS no longer issues), and handles each one:

- **When the target `task:<rest>` is not planned,** it rewrites **every** row holding the old key to
  `task:<rest>`. That includes coded, linked, merged and closed rows, so a bundle never splits. `BundledAt` is left
  unchanged, so the grace period does not restart.
- **When the target `task:<rest>` is already planned** (this can only happen after a rollback and a roll-forward,
  §13), it moves nothing and logs `bundles: <key> not moved: task:<rest> is already planned`. A planned bundle is
  final, and merging into it would hide rows from any plan.

Planned old-prefix bundles are left as they are: they are final, and the key rule in §6.4 still reads their code.

It logs `bundles: <n> row(s) moved to task: keys` and emits no event; `ApplyBundleLinks` emits none for a key
change today either.

A code comment and TC-1014 hold its rule. The migration is **removed in the release after next**, which D-118
records. After that, a future third prefix cannot be swept up by it.

**What the QA tool sees.** New bundles reach it with `task:` keys. Its proposals are keyed per bundle, so an
unplanned bundle gets at most one proposal set under its new key, the same as any first plan.

### Contacts: a guarded send path and one statement in the runbook

`destFor` (`notify.go:190`) passes every destination other than `tracker` through `normalizeDestination` and sends
to the group when that fails. A contact still holding the old word therefore goes to the group (TC-1009).

The runbook (§13) rewrites such contacts with one `UPDATE` and then restarts the dashboard, because contacts are
read once at boot (`dashboard/store_arcade_contacts.go:8-10`). The statement writes no event. Contacts are outside
the event stream by design (`contacts.go:321-323`).

### Events and traffic

- **Events** keep the old alias. They are history in the operator's database.
- **Traffic.** The runbook deletes the old stream (`DEL out:<old label>`).

## 8. The Integrations view and Contacts

The tracker block (`backoffice.html:1116-1160`, `view.go:545-570`, `integrations.go:366-419`) becomes **"Task
tracker"**. It has three tables.

**Connections**, one row per profile:

- **Shown to everyone:** the name, the state, the breaker, the people counts (people · GitHub-linked · usable
  numbers · login conflicts), `capped` (§6.2), and "N of the last 10 lookups unchecked".
- **Shown to auto-fix admins only:** the endpoint, the `unusable:` reason and the `products` lines.
- **Never shown:** the credential.

**Bindings**, one row per product: the connection, the product code, whether it is enabled, and a form. The form
has:

- a `<select>` of the installed profiles that allow the product;
- disabled options for `not installed: <name>` and `does not allow this product: <name>`, when the stored profile
  is one of those;
- a `none` option, which saves `connection=""` and is only valid when disabled;
- a product-code input and an enabled checkbox;
- a hidden `kind=task-tracker` (replacing `:1154`).

**People**, for auto-fix admins only, as today, with a profile column. Numbers stay masked
(`integrations.go:405-416`).

**The chip** takes the first rule that matches:

1. **Unusable:** an enabled binding names a profile that is not installed, is `unusable`, is auth-latched, or does
   not allow the product and code.
2. **Degraded:** an enabled binding names a profile that is `off`, unavailable or stale, or whose last 10 lookups
   were all unchecked; or the bound product is not in `GAOS_PR_TEMPLATE_PRODUCTS`.
3. **Connected:** at least one binding is enabled, and every enabled binding's profile is `on` and has refreshed.
4. **Off:** anything else.

The labels stay within `chipLabels` (`integrations.go:317-318`). The set-up line (`:1159`) names
`GAOS_TRACKERS_DIR` and links the tutorial.

**Contacts:**

- **Destination text.** The placeholder and help (`:1890-1891`), `errDestination` (`contacts.go:159`) and
  `app.js:124` say `tracker`. The old label (`:1852`) becomes `From the task tracker`.
- **The GitHub-account datalist** lists the people of every profile that has an enabled binding:
  - it is de-duplicated by lower-cased login, and when two profiles hold the same login, the one whose name sorts
    first wins;
  - it is shown to admins only.

  The form's product select is client-side, so one list serves every product.

## 9. Removing the private name

Every tracked line that names the operator's tracker, its service paths, its field numbers or its source paths is
reworded, and every tracked path containing its name is renamed. D-085 did the same for the sample product and
the domain (179 lines in 39 files).

**D-118 is the authority.** It covers:

- registers, designs and review reports;
- the private internals as well as the name: source paths, line numbers and field numbers.

In a review report, no finding, severity or count changes. `docs/designs/README.md:37-39` and
`docs/rules/gaos-design-review.md:71-73` are updated to name D-118 beside D-085.

The baseline count is 693 lines in 68 files (`git grep -ic` on `25a0467`):

| Class | Files | Treatment |
|---|---|---|
| `dashboard/` code, tests, template and script | 30 | §6.1 |
| `deploy/` | 3 | §4.3 |
| Live docs: `pustaka/docs/integrations/` (6 pages), `infra/environments.html`, `assets/toc/integrations.js` and `README.md` | 9 | §14 |
| Registers: `decision-log.html`, `brd.html`, `open-questions.html`, `qa-test-plan.html` and `changelog.html` | 5 | Reworded in place. The private name becomes "the operator's task tracker", and a service or source path becomes "the tracker's API". Meaning, numbers and dates stay. In `brd.html` this touches BR-64 and BR-68 (`:1312-1313`). In `qa-test-plan.html` the anchor `#go-task-tracker` becomes `#go-task-tracker`, the tag becomes `task-tracker`, and every link follows. |
| `docs/designs/`: 5 designs and 16 reviews | 21 | Reworded the same way. In the D-104 design and its security review, the private field numbers, source paths and line numbers become "the tracker's private API", with no numbers. |
| **Total** | **68** | 30 + 3 + 9 + 5 + 21 |

This design and its reviews (8 files) are reworded in phase D (§12).

**Renamed paths.**

- the three tracker Go files in `dashboard/` → `tasktracker*.go`;
- the tracker page in `pustaka/docs/integrations/` → `integrations/task-tracker.html`;
- the D-104 design → `gaos-third-party-tracker.md`, and its two reviews →
  `gaos-third-party-tracker-review-1.md` and `-security-review-1.md`.

Every link follows.

**The guard.** After phase D, `git grep -i -E '<pattern>'` returns nothing (TC-1013). No tracked file spells the
pattern:

- `check-stacks.sh` has no negative check on the old names;
- the TC-1013 register row says "the private name's pattern, kept in the ignored list".

The permanent guard is the operator's ignored list `deploy/local/forbidden-strings`, read by
`deploy/check-workspace.sh:281-361`. An agent may not read or write it, so the operator adds the line (§19). The
guard runs only where the list exists (`:361`), as under D-085.

**Residue outside the repository** (OQ-46's scope):

- git history before this release;
- the unknown-code comments GAOS has already posted on public PRs;
- the old docs URL in any archive;
- the comments GAOS has written on the tracker's own tasks.

## 10. The reference implementation (outside this repository)

The operator's tracker implements `gaos.tasktracker.v1.TaskTracker` in its own repository. It serves it on its
existing TLS gRPC listener, under its existing narrow integration grant. GAOS names no tracker; it states only
what any implementer must do. The reference implementation:

- maps its active users to `Person`;
- maps a task to `Task`: deleted becomes `DELETED`, archived becomes `ARCHIVED`, anything else is `ACTIVE`, and
  the QA's id becomes `qa_person_id`;
- reuses its scoped lookup, so an out-of-scope task answers `NOT_FOUND`;
- reuses its comment path, including the rate limit;
- adds the three methods to its grant's closed method list.

It ships **before** GAOS (§13). If a GAOS call reaches it before then, it answers either `UNIMPLEMENTED` (12,
unavailable, chip Degraded) or, if its grant check runs before routing, `PERMISSION_DENIED` (7, auth, chip
Unusable). Both outcomes are safe, because every use falls back to its off behaviour. The chip tells them apart.

**Follow-up after the rollback window** (D-118, due **2026-12-11**): the tracker removes its private methods from
GAOS's grant, or issues a contract-only credential and revokes the old one. On the GAOS host, the credential
backups (§13, step 2) are deleted then.

## 11. Tests (TC-1004 … TC-1024)

**New Go tests** in `dashboard`, against a fake contract server:

| TC | File | Test | Kind | Asserts |
|---|---|---|---|---|
| TC-1004 | `tasktracker_test.go` | `TestTheTrackerCodecMatchesTheContract` | Positive | Each method path, field number, wire type and `TaskState` value equals the proto's (parsed with a regexp). A mismatch fails with `the codec's <name> is <x>, the contract says <y>`. |
| TC-1005 | `tasktracker_test.go` | `TestTrackerProfilesLoad` | Positive | Two valid profiles load `on`, their `products` lines (`p-1 CODE`, `p-2 *`) are read, and comments are ignored. |
| TC-1006 | `tasktracker_test.go` | `TestTrackerProfileSkips` | Negative | A bad folder name, a plain file at the top level, a linked profile folder and a missing `GAOS_TRACKERS_DIR` are each skipped with a log line. |
| TC-1007 | `tasktracker_test.go` | `TestTrackerProfileRefusals` | Negative | Each of these gives `unusable: <reason>`: a missing `endpoint`, a host name in `endpoint`, a non-loopback IP without `ca.pem`, `ca.pem` with no PEM, `credentials` at 0644, a linked `credentials`, a missing `products`, and an `id`-only credential. An empty `credentials` gives `off`. A `credentials` replaced by a link after load is refused on reload. |
| TC-1008 | `tasktracker_test.go` | `TestTrackerUncheckedState` | Negative | `UNSPECIFIED`, an out-of-range state and OK without a `task` all give unchecked: no alert, a 5-minute cache entry, and a breaker still closed after 5 in a row. 10 in a row turn the chip Degraded. |
| TC-1009 | `notify_links_test.go` | `TestDestForRefusesAnInvalidDestination` | Negative | A contact whose destination is a bare word other than `tracker` goes to the group, never to the gateway. |
| TC-1010 | `thirdparty_test.go` | `TestSetThirdPartyPairConflict` | Negative | A second product enabling the same (profile, code), also in another letter case, gets 409 naming the holder. The same profile with another code is accepted, and so is another profile with the same code. |
| TC-1011 | `thirdparty_test.go` | `TestSaveThirdPartyNeedsAnAllowedConnection` | Negative | An enabled save with a bad name, an uninstalled profile, or a product or code that `products` does not allow each gets its 422 text. A disabled save with `connection=""` succeeds. An unknown-kind entry is dropped by the save. An entry with no connection is not ready. |
| TC-1012 | `tasktracker_flow_test.go` | `TestTrackerTwoConnectionsIsolated` | Positive | Two products on two profiles each route a login to their own tracker's person. One profile's open breaker leaves the other product ready. |
| TC-1014 | `bundles_test.go` | `TestMigrateBundleKeys` | Positive and negative | An unplanned legacy-prefix bundle with a coded open row, a merged row and a linked row moves whole to `task:<code>`, with `BundledAt` unchanged. A planned legacy bundle is untouched. A legacy key whose `task:` target is planned is not moved and is logged. A second run moves 0. |
| TC-1015 | `tasktracker_flow_test.go` | `TestTaskCodeComesFromTheKey` | Positive and negative | A `task:X` bundle writes back to X even when a member row's code was edited to Y after planning. A planned legacy-prefix bundle writes back to its suffix. A `pr:` bundle with a coded row writes nothing. |
| TC-1016 | `integrations_test.go` | `TestTrackerChip` | Positive and negative | One case per chip rule (§8): Unusable (not installed; not allowed), Degraded (off; stale; unchecked ×10; not in `GAOS_PR_TEMPLATE_PRODUCTS`), Connected, Off. |
| TC-1017 | `integrations_test.go` | `TestTrackerEndpointIsAdminOnly` | Negative | A non-admin's view holds no endpoint, no `unusable:` reason and no `products` line; an admin's holds all three. |
| TC-1018 | `contacts_page_test.go` | `TestContactsDatalistUnion` | Positive | Two profiles with enabled bindings give one de-duplicated list. A profile with no enabled binding adds nobody. |
| TC-1019 | `tasktracker_flow_test.go` | `TestTrackerAliasIsSanitised` | Negative | A username holding `:`, spaces or a newline gives an `ext:` alias that passes `sanitizeIDPart`. |

**Other checks:**

| TC | Automation | Kind | Asserts |
|---|---|---|---|
| TC-1013 | private-name guard (`git grep` with the pattern, then `deploy/check-workspace.sh` with the operator's list) | Negative | No tracked file or path matches the private name's pattern. Run by hand at the exit checklist. |
| TC-1020 | `check-stacks.sh` | Positive | `ok "prod.pr-trackers is a mode-700 directory of mode-600 files"`, `ok "prod mounts the task-tracker profiles read-only"` and `ok "prod passes GAOS_TRACKERS_DIR"`. |
| TC-1021 | `check-stacks.sh` | Negative | Each of these prints its `bad` line from §4.3: `prod.pr-trackers` at 755, a file in it at 644, and `prod.pr-trackers` as a regular file. Any other `*.pr-*` directory still prints "is not a regular file". |
| TC-1022 | `ensure-trackers-dir.sh` | Positive | `d=$(mktemp -d); deploy/ensure-trackers-dir.sh "$d/prod.pr-trackers"` prints the `created` line and exits 0, and `stat -c %a "$d/prod.pr-trackers"` is `700`. A second run prints `is a directory`. No deploy runs. |
| TC-1023 | `ensure-trackers-dir.sh` | Negative | `d=$(mktemp -d); touch "$d/x"; deploy/ensure-trackers-dir.sh "$d/x"` prints `bad "<path> must be a directory"` and exits 1. |
| TC-1024 | `check-workspace.sh` | Positive and negative | The deny-list check prints its `ok` line on the real `.claude/settings.json`, and its `bad` line on a copy with the entries removed (`GAOS_SETTINGS_FILE=<copy>`; the new check reads that variable when it is set, for this test). |

**Existing cases.**

- **Reworded only, same assertions:**
  - TC-839;
  - TC-842;
  - TC-843 (it no longer asserts the `active` filter, because the contract returns active people only);
  - TC-846;
  - TC-847;
  - TC-848 (the chip moves to TC-1016);
  - TC-851;
  - the D-110 destination and alias cases in `contacts_page_test.go` and `notify_links_test.go`.
- **An assertion changes** (old → new):
  - **TC-840:** the private paths and field numbers → the contract's. Codes 7, 8 and 16 stay auth.
  - **TC-841:** the env loading → profile loading. An IP literal and the CA off loopback are still required.
  - **TC-844:** "a second product gets 409" → the pair rule. The `OTHER` case at `thirdparty_test.go:49` is now
    accepted.
  - **TC-845:** the deleted flag and the status strings → `TaskState`.
- **Retired:** TC-849, the old mounts in `check-stacks.sh`. TC-1020 and TC-1021 replace it.

**The counts.**

- The register gains 21 entries (TC-1004…TC-1024), so it goes from 953 to 974, plus gitlab-forge's when they land.
- The retired-cases sentence (`qa-test-plan.html:20`) becomes "forty-five of them retired — forty-four with the CLI
  execution layer in v0.29.0 and one by D-118 — and struck rather than deleted".
- The Go unit-test count rises by **15**: TC-1004…TC-1012 is 9, and TC-1014…TC-1019 is 6.

## 12. Implementation phases

Go compiles the whole package, so the Go work is split by kind of change, not by file. Each phase ends green.

| # | Phase | Exit command |
|---|---|---|
| A | **Mechanical rename.** `git mv` the three Go files. Rename the identifiers package-wide, in every file of §6.1, along with the destination and template constants (now `DestTracker` and `FromTracker`). No behaviour change: the old env variables and wire format still work. | `cd dashboard && go vet ./... && go test ./...` |
| B | **Behaviour.** The proto file and the codec constants. Profiles. The binding and the handler. `MigrateBundleKeys`. The key rule. The unchecked class. The four uses. The views. `main.go`. TC-1004…TC-1012, TC-1014…TC-1019, plus the changed TC-840, 841, 844 and 845. | `cd dashboard && go vet ./... && go test ./...` |
| C | **Deploy.** `ensure-trackers-dir.sh`, `rebuild-restart.sh`, `check-stacks.sh`, the compose file, `.claude/settings.json` and `check-workspace.sh`. TC-1020…TC-1024. | `deploy/check-stacks.sh && deploy/check-workspace.sh`, then the TC-1022 and TC-1023 commands |
| D | **Name and docs.** The docs pages, the tutorial, the registers, the designs, the reviews, this file, the README and the design-review rule. TC-1013. | `cd pustaka && go run . check ./docs`, then the TC-1013 grep (empty) and `deploy/check-workspace.sh` |

## 13. The release, in order

1. **The tracker.** The operator's tracker ships §10 and is deployed. Verify it through Integrations after step 4,
   or with `grpcurl` from a shell with history off (the header carries the credential, and is visible in the
   process list while the call runs).
2. **The profile.** On the GAOS host:
   - **Record** each bound product's id and tracker code from the Integrations view, before the deploy.
   - **Back up** the old env line and the two old files into `deploy/stacks/prod.pr-legacy-backup/` (mode 700, files
     600; ignored and checked like every `*.pr-*`).
   - **Create** `deploy/stacks/prod.pr-trackers/<neutral-name>/` (mode 700) with four files, each mode 600:
     - `endpoint`: the old address;
     - `ca.pem`: the old certificate;
     - `credentials`: the old credential;
     - `products`: `<product-id> <CODE>`.
3. **The window.** On each bound product, no test-planner card may be pending or running:
   ```sql
   SELECT count(*) FROM Task WHERE deskId = '<id>' AND dedupKey LIKE 'bundle/%'
     AND status IN ['PENDING','READY','DISPATCHED','RUNNING']
   ```
   It must return 0. A `BLOCKED`, `DEFERRED`, `REVIEW` or `AWAITING_INPUT` card does not block the release: its key
   still yields its code (§6.4). If the count stays above 0 for 30 minutes, the operator decides whether to proceed.
4. **Deploy** GAOS from the release tag. Check the migration's log line.
5. **Rebind** at once, using the recorded values: `POST /products/<id>/third-party` with `kind=task-tracker`,
   `connection=<neutral-name>`, `productCode=<CODE>` and `enabled=on`.
6. **Contacts.**
   1. Run `UPDATE Contact SET destination = 'tracker' WHERE destination = '<old word>'` (the old word is in the
      operator's notes).
   2. Restart the dashboard container.
   3. Check that `SELECT count(*) FROM Contact WHERE destination = '<old word>'` returns 0, and that the Contacts
      page shows "From the task tracker" for those people.
7. **Verify.**
   - Integrations shows **Connected**, with counts equal to the old ones.
   - A test PR with an unknown code gets the alert.
   - Delete the old traffic stream.
8. **Clean up.** Remove the old env line and the two old files. The backups stay until the follow-up on 2026-12-11
   (§10).

**Rollback.**

0. Move `deploy/stacks/prod.pr-trackers` out of `deploy/stacks/` (to `~/gaos-parked/`). The old tag's
   `check-stacks.sh` refuses any `*.pr-*` that is not a regular file, and the old deploy runs it.
1. Restore the env line and the two old files from `prod.pr-legacy-backup/`.
2. Run the window check (step 3).
3. Deploy the previous tag.
4. Run the reverse `UPDATE` (`'tracker'` → the old word), then restart.
5. Re-save the old binding through the old form.

**Accepted cost of a rollback.**

- **Split bundles.** While rolled back, the old code re-keys open coded rows to the old prefix, but merged and
  linked rows stay on `task:`. A bundle can therefore split and be planned twice.
- **Roll-forward.** On roll-forward, the migration moves only the rows whose `task:` target is not yet planned, and
  logs the rest.
- **Rebinding.** A roll-forward always rebinds (step 5), because the old form saves an entry without a
  `connection`.

## 14. The docs hub

| Page | Change |
|---|---|
| `pustaka/docs/integrations/task-tracker.html` (renamed) | The concept: what a binding gives, the three methods, the rules and trust row from §3.2, the status classes, BR-63, the Integrations block, and the blast radius of code 8. |
| `pustaka/docs/guide/connect-a-task-tracker.html` (**new**, the tutorial) | Seven steps, using an invented tracker, "Acme Tasks": **1.** implement the contract: download the proto, generate a server in any language, and follow the scope, status, paging and evolution rules; **2.** issue a credential limited to the three methods; **3.** serve TLS with a self-signed certificate for a private IP; **4.** install a profile: the four files, their modes, the `products` lines, a neutral name, and one profile per tracker credential; **5.** bind a product; **6.** verify: Integrations, a PR with an unknown code, and `grpcurl` with the history warning; **7.** troubleshoot: every `unusable:` reason and its fix, the chip rules, and the unchecked counter. The proto and the rules are the specification, so the tutorial contains no server code. |
| `pustaka/docs/downloads/task-tracker-v1.proto` (**new**) | §3.1. |
| `integrations/overview.html`, `pull-requests.html`, `pr-agents.html`, `agents.html`, `traffic.html`, `infra/environments.html` | Reworded. The env table drops the three old variables and adds `GAOS_TRACKERS_DIR`. |
| `pustaka/docs/assets/toc/integrations.js`, `pustaka/docs/assets/toc/guide.js` | The renamed page and the tutorial. |
| `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js` | The release note and `product.semver`. |
| `README.md` | Its three mentions become "a task tracker (the task-tracker contract)". |

Every page uses only the component vocabulary in `pustaka/ai/AUTHORING_SPEC.md`.

## 15. Registers

- **D-118.** The contract, the profiles, the per-product binding, the removal of the name and internals, and the
  migration's removal in the release after next. It quotes the three operator decisions and records the follow-up
  due on 2026-12-11 (§10).
- **BR-63 is amended sentence by sentence.** Every other sentence stays word for word.

  | Sentence | Change |
  |---|---|
  | 1, "A third-party platform is bound to one product at most, and an instance binds one product per platform kind." | Becomes "A product binds at most one task tracker. Each enabled binding names a connection the deployer installed, no two enabled bindings share a (connection, product code) pair, and a product reaches only the people of its own connection." |
  | The alias sentence, which named the old alias | Becomes "The one stored identifier is the alias `ext:<username>` in ContactNotified." |
  | All others: the data-handling sentence, the counts and per-person-table sentence, and the one-note sentence | Unchanged. gitlab-forge's edit ("GitHub logins" → "forge logins") falls in the data-handling sentence, which this design does not touch. Whichever lands second keeps both. |
- **BR-64 and BR-68** are reworded (§9).
- **BR-73 (new).** "A product-bound third-party platform (a `ThirdPartyLink` kind) is reached only through a
  contract GAOS publishes. Its connection's endpoint, certificate, credential and the products and codes it may serve
  are installed by the deployer, never set from the back office."
- **OQ-44** is reworded: the binding now has four fields, and the kind is `task-tracker`. It stays open.
- **OQ-45** gets a note: the deny-list now covers `deploy/stacks/prod.*`. The shell path is still open.
- **OQ-46 (new).** Should history be rewritten again, by D-096's procedure, and what should be done about the residue
  outside the repository (§9)?
- **The counts:** rules 69 → 70; decision entries 111 → 112; open questions 45 → 46; tests 953 → 974, with one more
  retired.

## 16. Alternatives

- **REST/JSON instead of gRPC.** Rejected for now:
  - the reference tracker already serves gRPC with TLS and a narrow grant;
  - GAOS's client, breaker, traffic record and tests are built around gRPC.

  A REST transport for the same messages can come later.
- **Keep the private API and add a driver per tracker.** Rejected by operator decision 1.
- **Endpoint and file paths on the binding.** Rejected (§4.2).
- **One product per instance, with one connection.** Rejected by operator decision 3. The cost is one map, one loop
  per profile and a changed conflict rule.
- **A code migration for contacts.** Rejected: the code would have to name the old word.
- **DNS host names and system roots.** Rejected: no tracker needs them, and they widen trust.
- **`RESOURCE_EXHAUSTED` as plain backoff** (critic, round 2). Declined: the reference tracker uses it for lock-out
  (D-104 SEC-7), so the latch stays. Its blast radius is one profile.

**Overlap with gitlab-forge.** Both designs change the same code files: `main.go`, `bundles.go`, `testplanner.go`,
`notify.go`, `fixprpoll.go`, `traffic.go`, `integrations.go`, `compose.prod.yaml` and `rebuild-restart.sh`. The
overlap includes the write-back URL lines (`testplanner.go:242`, `:360`) and `whoFor` (`notify.go:106`, `:263`).
Both also touch BR-63, BR-68, `pr-agents.html`, `agents.html`, `traffic.html` and `infra/environments.html`.

**Whichever design merges second rebases onto the other.** This design's anchors are re-derived then. Its behaviour
does not depend on gitlab-forge's, apart from the BR-63 sentences in §15 and the reserved `Person` fields.

## 17. Risks

| Risk | Mitigation |
|---|---|
| A bundle in flight at the release | The key rule (§6.4) still reads its code; the window (§13, step 3) |
| The gap between deploy and rebind | Rebind immediately (§13, step 5) |
| The tracker is deployed late | Every use falls back; the chip shows Degraded or Unusable (§10) |
| A contact keeps the old word | It goes to the group (TC-1009); §13, step 6 |
| The rename misses a line | TC-1013 and the operator's pattern |
| A tracker leaves `state` unset | The unchecked class, counter and chip (§3.2) |
| A product binds a credential or code not meant for it | The `products` file pins product and code |
| A code-8 latch pauses every product on one profile for up to an hour | Accepted: it is the lock-out signal. One profile per tracker credential keeps the blast radius to the products that share that credential |
| The old credential still reaches the private methods | The follow-up on 2026-12-11 (§10) |
| A rollback splits bundles | Accepted, stated in §13; the migration refuses to merge into a planned key |

## 18. Non-goals

- A REST transport, DNS endpoints and system roots.
- Rewriting history (OQ-46).
- More than one binding of a kind on one product.
- GitLab login routing. It is reserved in the contract and belongs to gitlab-forge.
- Behaviour changes beyond §3.2's unchecked class, §6.4's key rule and §7's migration.
- The PR template's wording, which belongs to the product's own repository.

## 19. Exit checklist

- [ ] Phases A–D are green.
- [ ] TC-1013: the private-name pattern matches no tracked file or path.
- [ ] The QA register, the counts, the changelog and semver are in the same change.
- [ ] The reference tracker is deployed.
- [ ] The runbook (§13) has run on every prod, and Integrations shows Connected wherever a binding exists.
- [ ] The operator adds the private name's pattern to `deploy/local/forbidden-strings`.
- [ ] The follow-up is done on 2026-12-11: the grant is narrowed and the backups are deleted.
