# Security review: `docs/designs/aimanager-switch.md` (ai-manager switch, D-133 / BR-77)

## What this proposes

- **The switch.** One on/off value for the whole deployment, named "ai-manager". It is OFF by default and OFF after the upgrade. It is stored as an `AiSwitch` row in ArcadeDB, or in memory, where it resets to OFF on every restart.
- **The control.** One button on `/app/integrations`, which posts to `POST /integrations/aimanager`. Only an account on the `GAOS_AUTOFIX_ADMINS` list can use it. Switching ON first runs the adapter's Smoke check, and stays OFF if the check fails.
- **The gates while OFF.**
  - G1: the ai-manager client sends no request. Result polling is exempt, and so is a Smoke whose context carries a "probe key".
  - G2: board and desk dispatch are refused.
  - G3: the scheduler and the auto-fix and API auto passes start nothing.
  - G4: the boot Smoke is skipped.
- **Dropped work while OFF.** Work arriving from outside GAOS (forge events, the task API, QA reports, CI results, automation hand-offs) is dropped, not queued. Each drop raises one deduplicated `NoticeRaised` bell notice of kind `ai:dropped`, never a WhatsApp message. Work that follows from an agent's own finished turn is still created and waits.
- **No new event type**, so the BR-05 event catalog is unchanged. A switch change is written to the process log and to the row's `ChangedBy` / `ChangedAt`.

## How the existing system works, per this document

- Agent activity is governed only by environment variables read at boot: `GAOS_MODEL_MODE` selects the adapter and `GAOS_RUNNER` allows spending. Changing either needs a restart.
- The Integrations view shows ai-manager's state and controls nothing.
- Every outbound ai-manager call goes through `AIMClient.do` (Basic auth) or `AIMClient.admin` (admin key).
- A running turn cannot be cancelled (OQ-26), so it is polled to its end.
- Admin-only back-office routes check the signed session, then `autoFixAdmin`. The gate applies the same-origin check and the session check to every non-bearer route.

**A correction to the rubric's premise.** The rubric says the back office "authenticates nobody". In this tree that is out of date:

- `auth.go:374-396` verifies a signed, expiring cookie.
- `auth.go:616-639` enforces the origin check and the session check on every route that is not a bearer route.
- `brd.html:157` records real sign-in since D-079. What is still missing is roles (OQ-37). The only privilege split is the mode-600 admin file read at `handlers_autofix.go:18-38`.

So the rule "admin only" in §3 can be implemented as written.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | If far side fails |
|---|---|---|---|---|
| browser → `POST /integrations/aimanager` | signed session (`auth.go:621`) | `autoFixAdmin` (`handlers_autofix.go:18`) | form `on=0/1`, body cap, origin check (`auth.go:647`) | Smoke failure: stays OFF |
| dashboard → ai-manager | Basic login / admin key (`aimanager.go:155`, `aimanager_admin.go:62`) | the new `Off()` gate in `do`/`admin` | the egress pass (unchanged) | `errAIMOff` / existing error paths |
| dashboard → ArcadeDB | database user | grants | none new | read error: **unspecified** (SEC-2) |
| forge / API / QA → intake | webhook / bearer (unchanged) | unchanged | refs only, no outside text in the notice (`defects.go:230-236` validates the IDs) | drop plus notice |

---

### SEC-1 A concurrent ON can silently undo an emergency OFF - Severity: Medium
- **Component:** `POST /integrations/aimanager` handler (§3)
- **Evidence:** `docs/designs/aimanager-switch.md:58-60`. The ON path runs `Adapter.Smoke` first, which waits up to 15 s (`dashboard/adapter_aimanager.go:58`), and only then calls `SetAISwitch(ctx, on, actor)` (`aimanager-switch.md:38-39`). The setter is an unconditional write.
- **Attack path:**
  1. Admin A posts `on=1`, and the Smoke starts.
  2. Admin B, or A in a second tab, posts `on=0` to stop agents because one is misbehaving.
  3. A's Smoke finishes and writes ON last.

  The kill switch now reads ON, and nobody is told their OFF was overwritten. A stale form re-post of `on=1` has the same effect.
- **Remediation:** Make the setter compare-and-set. The form carries the `ChangedAt` it rendered. `SetAISwitch` refuses with 409 when the stored `ChangedAt` differs, or when an OFF was recorded after the ON request began. Alternatively, an OFF always wins over an ON that started before it. Add a test for the interleaving.
- **Effort:** small

### SEC-2 G1, the stated guarantee, fails open - Severity: Medium
- **Component:** `AIMClient.Off` (§4)
- **Evidence:**
  - `docs/designs/aimanager-switch.md:73-74` says "nil means on".
  - The only production constructor is `dashboard/modelconfig.go:209`, and the design sets `Off` later, in `main.go`.
  - `AISwitch(ctx)` returns an error (`aimanager-switch.md:38`), but the design never says what `Off()` returns when that read fails.
- **Attack path:** There is no adversary. Any construction path that misses the `main.go` assignment, or a store read error such as ArcadeDB being unreachable, lets every turn and every admin call through while the operator believes agents are off. The design calls G1 "the guarantee" (`:73`).
- **Remediation:**
  - Set `Off` inside `selectAdapter`/`modelconfig.go`, where the client is built.
  - Make a nil `Off` mean OFF in production code. Client-only tests can pass `func() bool { return false }` explicitly.
  - Specify that a read error means OFF.
  - Serve `Off()` from the in-memory projection that `load` fills, so it never makes a database round trip per request.
  - Add tests for nil `Off` and for an `Off` whose store read errors.
- **Effort:** quick-win

### SEC-3 The context-value "probe key" bypasses G1 more widely than needed - Severity: Medium
- **Component:** G1 exemption (§4)
- **Evidence:**
  - `docs/designs/aimanager-switch.md:68` exempts "a request whose context carries the switch handler's probe key" in both `do` and `admin`.
  - Smoke needs only the provider list (`dashboard/adapter_aimanager.go:60`).
  - Context values survive `context.WithoutCancel`, which the poll path already uses (`adapter_aimanager.go:257`).
- **Attack path:** A future change derives a goroutine or a background context from the switch handler's request context. Any submit, provision, `PutFiles` or `DeleteSession` made from that context then passes G1 while the switch is OFF. This is a capability carried implicitly, and nothing in the type system limits where it reaches.
- **Remediation:**
  - Exempt by method and path: only `GET` on the providers endpoint that `Providers` calls, and only in `do`.
  - Do not exempt `admin()` at all.
  - If a context key is kept, make it an unexported type that is accepted only for that one path.
  - Add a test that a submit made with the probe context is still refused.
- **Effort:** quick-win

### SEC-4 While OFF, a conversation prune leaves gateway sessions alive, with no retry - Severity: Medium
- **Component:** G1 versus the D-082 prune (§4)
- **Evidence:**
  - `docs/designs/aimanager-switch.md:79-81` says the switch blocks session deletion during a prune.
  - `dashboard/conversation.go:499-515` counts a refused deletion as `SessionsFailed` and does not retry.
  - `dashboard/aimanager_admin.go:139-141` says a session id lets its holder continue the conversation.
- **Attack path:** An operator prunes a conversation while OFF, for example to retire sensitive context. The record is pruned, but the gateway session and its transcript remain until the gateway expires them. Whoever holds the session id can keep using it. The operator's deletion control is quietly reduced to "best effort, later maybe".
- **Remediation:** Choose one, and state it in the design:
  - exempt `DELETE /admin/sessions/{id}` from G1, since it starts no turn and spends nothing; or
  - refuse the prune while OFF with an explicit message; or
  - record the failed session ids and retry them after ON.
- **Effort:** small

### SEC-5 A privileged control change leaves no durable audit record - Severity: Medium
- **Component:** §2 state, BR-05
- **Evidence:**
  - `docs/designs/aimanager-switch.md:47`: no event, only a process log line.
  - `:174`: no history beyond the last change.
  - `brd.html:157`: "most events carry no actor".
- **Attack path:** An admin account, or a session cookie stolen from one, turns agents ON or OFF. The only durable trace is overwritten by the next change, and the stdout log is not part of the append-only record. Nobody can reconstruct who enabled spending, or when.
- **Remediation:** Emit an existing event type into the same mutation, for example a `NoticeRaised` of kind `ai:switch` carrying the actor handle and the new value. That fits inside BR-05's closed catalog in the same way §5.2's `ai:dropped` does. Then drop "no history" from the non-goals.
- **Effort:** quick-win

### SEC-6 The ON path could make an outbound call before every refusal has run - Severity: Low
- **Component:** handler ordering (§3)
- **Evidence:**
  - `docs/designs/aimanager-switch.md:54-58` lists the refusals and the Smoke in separate bullets, with no order between them.
  - The existing pattern refuses a replay view explicitly at `dashboard/handlers_prs.go:270`.
  - The handler cited as the model, `handlers_bo.go:1135-1146`, caps the body at 8 KiB, not the 4 KiB the design states.
- **Attack path:** An admin on a replay view, or a non-admin if the checks were placed in the wrong order, triggers an outbound Smoke before being refused. Repeated `on=1` posts by an admin each cause a 15-second outbound call.
- **Remediation:** Fix the order in the design: session, admin, replay (refused before anything else), body cap and parse, compare-and-set precondition (SEC-1), Smoke, then write. Correct the body-cap reference.
- **Effort:** quick-win

### SEC-7 "Changed by X" identity is underspecified and shown to every signed-in account - Severity: Low
- **Component:** §2 `ChangedBy`, §3 view line
- **Evidence:**
  - `docs/designs/aimanager-switch.md:32` ("actor handle") and `:51` ("changed by X"), shown to non-admins too (`:57`).
  - `actorOf` returns the email (`dashboard/handlers_conversation.go:116-118`).
  - `actorHandle` is an unsalted 8-hex SHA-256 of the email (`dashboard/handlers_prs.go:250-253`).
- **Attack path:**
  - If the implementer picks `actorOf`, admin email addresses are stored and shown to every account.
  - If they pick `actorHandle`, anyone who can guess candidate addresses can reverse it.
- **Remediation:**
  - Name the function: `actorHandle`, `handlers_prs.go:250`.
  - State that the email itself is never stored or rendered.
  - Consider showing "an admin" to non-admins.
- **Effort:** quick-win

### SEC-8 The drop-notice dedup scan and notice volume are unbounded - Severity: Low
- **Component:** §5.2 `aiDropLocked`
- **Evidence:** `docs/designs/aimanager-switch.md:97-108`. The dedup looks for an existing notice with the same text since `ChangedAt`, while holding `s.mu`. The text includes `ref`, so each distinct pull request, defect or API request produces a new notice.
- **Attack path:**
  - A forge account that can open many pull requests, or an API client that sends many distinct requests while OFF, grows the bell and the event log by one notice each.
  - Each intake scans the earlier notices while holding the store lock.
  - The volume is less than the cards this work would otherwise create, but it lasts as long as the switch stays OFF, which is the default.
- **Remediation:**
  - Index the dedup by (product, kind, text) instead of scanning.
  - Cap notices per product per switch period, then collapse further drops into one "and N more" notice.
- **Effort:** small

### SEC-9 Turning agents OFF requires the admin file; there is no break-glass OFF - Severity: Low
- **Component:** §3 authorisation
- **Evidence:**
  - `docs/designs/aimanager-switch.md:54-57`: the same `autoFixAdmin` check guards ON and OFF.
  - `handlers_autofix.go:17-25`: a missing or loose admin file means nobody qualifies.
- **Attack path:** An agent is being steered by a forged pull request or a hostile defect report. If the admin file is missing or its mode has drifted, nobody can switch OFF from the page, and the only fallback is a restart with `GAOS_RUNNER=off`.
- **Remediation:** Either let any signed-in account switch OFF (the safe direction) while ON stays admin-only, or explicitly record why not. Either way, document the restart fallback in the ai-manager docs page (§8).
- **Effort:** quick-win

---

Notes outside the four-label scale:

- No credential handling changes. The Smoke error text goes to the log, not the reply (`aimanager-switch.md:59-60`). That matches TC-284 (`aimanager.go:139-140`).
- The `ref` in the drop notice comes from regex-checked IDs (`defects.go:230-236`), so outside text does not reach the bell.
- The published docs pages in §8 should name the environment variable only, never the admin file's path or host.

Counts: Critical=0 High=0 Medium=5 Low=4
