# Policy card timeline and the docs-app deploy step

Status: **Revision 1, v0.97.0.** Written by a worker fork of the operator's session; the EGM goldfish review of `docs/rules/gaos-design-review.md` could not run (a fork spawns no subagent) and is **pending**. Reviewer: read sections 3, 4 and 6 first.

## 1. The problem

A policy card (v0.95.0/v0.96.0) is DONE the moment both pull requests are merged, but the documentation portal only shows the change after the docs app is rebuilt. Nobody can see, from GAOS, *when* the card entered the backlog, when a worker took it, when each PR opened and merged, or when the change reached production. The portal asked for this ("history icon" and a UI/UX timeline on the read-only page).

## 2. Decisions

1. **The worker triggers the deploy and waits for it.** After the second merge it `POST`s to a deploy hook on the docs host and polls until the hook says the new build is live. The card is DONE only then, so "DONE" means "in production". With the hook unset the worker behaves exactly as in v0.96.x (DONE at merge).
2. **Closed step vocabulary, no new event type (BR-05).** Steps ride on the existing `TaskMoved` step note (`Rule policy-sync:step`). The only texts are: `masuk backlog` (derived from `TaskPlanned`), `diklaim worker`, `PR <repo> #<n> dibuka`, `PR <repo> #<n> ter-merge`, `deploy docs app dipicu`, `deploy selesai (<sha7>)`, `selesai`, `gagal (<code>)`. `<repo>` is the configured `owner/repo`; `<code>` is a `BlockReason` code; `<sha7>` is 7 hex characters. No name, note or secret appears in a step.
3. **The timeline is read from events, never stored.** `PolicyTimeline` folds the card's events from the per-task index (`taskEventsLocked`). A card from before this release has no step notes; its timeline degrades to its status transitions.
4. **One public surface.** `GET /ro/{token}/timeline` (same token, GET-only, no cookie) answers JSON for the page's poll; the policy-events answers gain `milestones`.

## 3. The deploy step

`GAOS_POLICY_SYNC_DEPLOY_URL` (the hook's `/deploy` URL), `GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE` (read every run), `GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE=1`.

Contract assumed of the hook (built on the docs host, not here): `POST /deploy` with `Authorization: Bearer <token>` and an empty body answers 200/202 `{"id","state"}`; a `POST` while a deploy runs answers the running id. `GET /deploy/<id>` answers `{"id","sha","state":"running|succeeded|failed","startedAt","finishedAt"}`.

Flow: note `deploy docs app dipicu`; poll every 3 s for at most 4 minutes; `succeeded` (or `ok`) → note `deploy selesai (<sha7>)` and the card closes DONE; `failed` → FAILED `policy-sync-deploy`; 401/403/other 4xx → FAILED `policy-sync-deploy`; network error, 5xx, 429, timeout of the poll → retry (READY with the existing backoff). A retry runs both merges again, which answer "already applied", and reaches the deploy step: only the deploy is repeated, and a second `POST` while one runs returns the running id.

Safety: no redirects; 20 s per call; 8 MiB body cap; the token is never in an event, log or error. https is required; plain http and a private/LAN host are allowed only with `ALLOW_PRIVATE=1`, and then only the configured host is ever dialled. Without it, a literal private IP in the URL is a `policy-sync-config` failure.

## 4. Timeline and milestones

`TimelineStep{At, Kind, Label, Status, Column, Detail}`; kinds `backlog, claimed, pr-opened, pr-merged, deploy-start, deploy-done, done, failed, status`. `milestones{mergedAt, deployStartedAt, deployedAt, doneAt}` in the API answer (unix, 0 when not yet). mergedAt is the time of the last merge when two repositories are merged or already applied.

## 5. The read-only page

For `source:policy` task cards only. A server-rendered vertical stepper ("Perjalanan tugas"): dot, label, column chip, WIB time, delta to the previous step; header "Langkah n dari N" and a progress bar; future steps (diklaim, PR kebijakan, PR dokumentasi, selesai) are muted. Poll `/ro/{token}/timeline` every 4 s while the card is not terminal and the tab is visible. Laws of UX: Jakob (vertical stepper), Goal-gradient and Zeigarnik (progress, unfinished muted), Doherty (first paint server-side, <400 ms), Von Restorff (active pulses, failed marked), Miller (a PR's two rows stay compact), Aesthetic-usability. Motion (Emil Kowalski): transform and opacity only, custom ease-out, <=300 ms, 50 ms stagger on first paint only, no motion for polls beyond a 150 ms text cross-fade, `prefers-reduced-motion` removes pulse and stagger.

## 6. Risks

1. The worker now waits up to 4 minutes on an external host; the per-pass bound becomes `psPassLimit` + 4 minutes when the hook is set.
2. The hook token authorises a build of the docs app. Scope it to that one action; rotate by replacing the file.
3. The timeline is public to whoever holds the link; it carries times, repository labels and PR numbers only.
4. A hook that reports `ok` without a new build is outside GAOS's reach.

## 7. Tests

httptest fakes for the hook (success, slow, 401, `failed`, resume after a transient failure), closed and secret-free events, timeline order and degradation, `/ro/.../timeline` GET-only and free of personal data, milestones in the API, template render and escaping. Registered in `qa-test-plan.html` (TC-1169 to TC-1179).
