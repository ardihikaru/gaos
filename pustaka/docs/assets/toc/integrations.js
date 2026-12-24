/* ToC part — group "Integrations" (v0.45.0, D-085; the Brain Town feed v0.46.0, D-086).
   Every external system GAOS talks to: the picture, how any client and the
   QA tools connect (with tutorials), and the ai-manager calls in full.
   Page leaves keep the key order id, file, title, desc, tags, sections. */
window.DOCS.nav.push({
  group: "Integrations",
  pages: [
    {
      id: "integrations-overview", file: "integrations/overview.html", title: "How integration works",
      desc: "Every external system GAOS talks to, which side starts each call, how each is authenticated, and the two round trips that matter: a question answered and a test result pushed.",
      tags: ["integration", "api", "webhook", "ai-manager", "qa", "architecture", "tokens"],
      sections: [
        { anchor: "picture", title: "The picture", text: "Clients and the QA tools, the machine API, GAOS, ai-manager and the worker in the product's workspace." },
        { anchor: "connections", title: "Every connection", text: "Twelve connections: direction, paths, auth, credential file and who starts each." },
        { anchor: "tokens", title: "Three GAOS tokens, never equal", text: "Admin, QA and outbound tokens; equal tokens disable the API." },
        { anchor: "question-round-trip", title: "A question round trip", text: "Ask, answer in the back office, the webhook with its retries, or poll." },
        { anchor: "results-push", title: "A results push", text: "CI results pushed by the QA tools, or pulled by the operator's button." },
        { anchor: "a-turn", title: "A model turn", text: "Submit, poll, extract the handoff; workspace provisioning first." },
        { anchor: "external-task", title: "A task from an outside platform", text: "POST tasks, the checks, the card, the dispatch answer, polling by externalId." },
        { anchor: "bundle", title: "A bundle to a test plan", text: "PR template, bundle key, all finished, the test-planner card, the QA tool's case proposals, DONE." },
        { anchor: "notice", title: "A notice", text: "The routing order: contact, the task-tracker person by verified login, the group." },
        { anchor: "task-tracker", title: "A bound task tracker", text: "ListPeople, GetTask, AddComment and RecordMerge over TLS through the task-tracker contract; the breaker and the fallback." }
      ]
    },
    {
      id: "webhooks-and-clients", file: "integrations/webhooks-and-clients.html", title: "Webhooks and external clients",
      desc: "How any external platform integrates with GAOS: register a client, ask and answer through the inbox API, receive the answer webhook, verify and troubleshoot, with tutorials for the QA tools, ai-manager and a new client.",
      tags: ["webhook", "client", "registry", "inbox", "tutorial", "token", "mobile", "curl"],
      sections: [
        { anchor: "register", title: "Register a client", text: "The clients file line, the token file, products, origin, reserved names and every refusal." },
        { anchor: "inbox-api", title: "Ask, poll and answer", text: "Three curl calls against the inbox API." },
        { anchor: "webhook", title: "The answer webhook", text: "URL, headers, body, success, timeout, retries, idempotency and the URL rule." },
        { anchor: "verify", title: "Verify it", text: "The Integrations view, the boot log, health and a round trip." },
        { anchor: "troubleshooting", title: "Troubleshooting", text: "401, 503, 403, 404, id-taken, no webhook, retries, a missing client." },
        { anchor: "tutorial", title: "Tutorials", text: "Step by step: the QA tools and their three tokens, ai-manager's credentials and switches, a new mobile client." }
      ]
    },
    {
      id: "ai-manager-api", file: "integrations/ai-manager-api.html", title: "ai-manager REST reference",
      desc: "Every ai-manager endpoint GAOS calls: method, path, auth, headers, bodies, the status codes GAOS distinguishes and what it does on each, timeouts and polling, and the GAOS function that calls it.",
      tags: ["ai-manager", "rest", "api", "gateway", "reference", "chat", "workspace", "session"],
      sections: [
        { anchor: "configuration", title: "Configuration", text: "GAOS_MODEL_MODE, GAOS_AIM_URL, the chat login and admin key files, tenant, polling, deadline, session age, GAOS_RUNNER." },
        { anchor: "ai-profiles", title: "AI Profiles & centralized routing", text: "Single-gate routing through the Default AI Profile across dispatch, workspaces, switch probe, egress, closeRun, and session resumption." },
        { anchor: "common", title: "Common behaviour", text: "The two helpers, headers, the 30 s timeout and the status map." },
        { anchor: "chat", title: "POST /v1/chat", text: "Submit a turn: body, request id, accepted and refused." },
        { anchor: "result", title: "GET /v1/requests/{id}/result", text: "Ask about a turn every 2 s until it ends, and what each status means; the reply fields GAOS reads." },
        { anchor: "answer", title: "POST /v1/questions/{id}/answer", text: "Answer a question and resume; fallback to a plain chat." },
        { anchor: "providers", title: "GET /v1/providers", text: "The boot check and the vendors pane." },
        { anchor: "provision", title: "POST /admin/workspaces/provision", text: "Create a product's workspace." },
        { anchor: "files-get", title: "GET /admin/workspaces/{id}/files", text: "Read a workspace's manifest; the drift check." },
        { anchor: "files-put", title: "PUT /admin/workspaces/{id}/files", text: "Replace a workspace's files with the published Blueprint." },
        { anchor: "session-delete", title: "DELETE /admin/sessions/{id}", text: "Delete a gateway session on prune." },
        { anchor: "not-called", title: "Calls GAOS never makes", text: "What GAOS does not use." },
        { anchor: "gaps", title: "Known gaps against ai-manager's docs", text: "412 not retried, 423 read as a workspace, unread fields, the deadline." }
      ]
    },
    {
      id: "pr-agents", file: "integrations/pr-agents.html", title: "Pull-request agents",
      desc: "GAOS reacts to pull-request activity: which cards a pull request, a merge and a staging deploy open, the labels, the review it posts, the staging callback Jenkins calls, and the WhatsApp notice and contact registry.",
      tags: ["integration", "github", "pull request", "review", "staging", "jenkins", "whatsapp", "qa tool"],
      sections: [
        { anchor: "routing", title: "What opens what", text: "A pull request, a merge and a staging deploy; the cap, the draft and fork filters." },
        { anchor: "linked-repos", title: "Linked repositories", text: "Only linked repositories start GAOS's flows; an auto-fix admin links and unlinks them on the product page; the checks, the toasts and what an unlink does (D-127); each repository carries its kind, set from a select." },
        { anchor: "card-repository", title: "Which repository a card is worked in", text: "The chip, the popover, the filter and No repo: read from the card's key, never stored; the last check of a linked repository (D-139)." },
        { anchor: "assignment", title: "Which agents a product has", text: "Assigned agents switch the flows on per product; see Agents, severity and review fixes." },
        { anchor: "labels", title: "The labels", text: "A closed vocabulary, one per family; manual and QA-tool cards are never dispatched." },
        { anchor: "review", title: "The review", text: "The gaos-pr-review block; GAOS screens and posts it as a comment." },
        { anchor: "settings", title: "The settings", text: "The GitHub token, the staging credentials, the WhatsApp URL, login and group, the over-http switches for the review alert and the merge confirmation link, the cap." },
        { anchor: "review-fix", title: "A low finding fixed by an agent", text: "A draft into the reviewed pull request's own branch." },
        { anchor: "staging", title: "The staging callback", text: "HTTP Basic, one credential per product, and every answer." },
        { anchor: "unit-checks", title: "Unit tests come from the repository's CI", text: "A watched repository's merge is read from its own GitHub Actions check; a failure is a defect held for an auto-fix admin (D-105)." },
        { anchor: "qa", title: "The QA tool does the e2e work", text: "A job GAOS starts and polls; the QA-case line; the two routes live in the QA tool." },
        { anchor: "whatsapp", title: "WhatsApp and the contacts", text: "One line and up to three link lines, the pull request's URL and the card link under GAOS_PUBLIC_URL (D-109); who gets it — the person's contact, then their number in the bound task tracker, then the group, and a QA run's defect to the default recipient (D-110); the Contacts page, admin-only writes and the tracker destination; the pinned group; pr:merged to the author only, never a group (D-132)." },
        { anchor: "bundles", title: "Bundles from the PR template", text: "The task-manager code and links group pull requests; one test plan when all merged; the missing-code and unknown-code alerts." },
        { anchor: "failure", title: "When something is down", text: "What each failure does to the card." }
      ]
    },
    {
      id: "agents", file: "integrations/agents.html", title: "Agents, severity and review fixes",
      desc: "Which agents work on a product and what that switches on: assignment per product, the reviewer's severity on the board, requested changes on GitHub, low findings fixed into the reviewed branch, the card-source labels, the automation planner, the runbook, and the second release.",
      tags: ["agents", "assignment", "severity", "review", "request changes", "review fix", "labels", "automation planner", "test catalog", "release b"],
      sections: [
        { anchor: "overview", title: "What it gives you", text: "The filter, the gate, the severity, requested changes, review fixes, the source labels." },
        { anchor: "assignment", title: "Assignment", text: "Three states of a product, the roles it switches, who may change it." },
        { anchor: "severity", title: "Severity on the board", text: "The severity:* label: a chip, a column, a filter with Medium or worse." },
        { anchor: "review-event", title: "Comment or request changes", text: "Request changes for medium and worse on a configured product; never approve; the dismissal line." },
        { anchor: "review-fix", title: "Low findings fixed by an agent", text: "A draft into the reviewed branch: when, the settings, the checks, what happens next." },
        { anchor: "source-labels", title: "Where a card came from", text: "source:api and source:bundle mark the cards assignment does not gate." },
        { anchor: "automation-planner", title: "The automation planner", text: "Since v0.74.0 (D-111): Orion decides from a pull request's test scenarios whether to automate a case, update its spec, add an epic to the test catalog as a draft pull request, or do nothing; what it reads, what it may output, the catalog pull request's guards, claude-opus-5-5 and GAOS_MODEL_AUTOMATION_PLANNER, GAOS_PLANNER_DAILY; every outcome waits for a person's release." },
        { anchor: "runbook", title: "Set it up for a product", text: "Assign the reviewer, unit-test, QA, fixer and automation-planner agents; the branch patterns." },
        { anchor: "data-flow", title: "How it works: the data flow", text: "Three flows step by step: a staging deploy runs and creates automation; a new spec is approved, merged and run; a pull request is reviewed and a low finding fixed." },
        { anchor: "release-b", title: "The second release", text: "Built in v0.65.0: repository kinds, creating missing automation on staging, approved specs the QA tool may auto-merge (off by default everywhere) and GAOS then runs; unit tests from the repository\'s CI result — the GitHub Actions check GAOS reads, or the result Jenkins posts (v0.68.0) — with the workflow template and the Jenkins stage." },
        { anchor: "repo-kind-choose", title: "Which kind do I choose?", text: "Set the kind of a repository from the product page: Backend only for a Go service, none for a web app, an automation suite or documents, and what each choice changes." },
        { anchor: "release-b-unit", title: "Unit tests from the CI result", text: "Turn it on, the two result sources, the watch, the check GAOS reads or the result Jenkins posts, the held defect, the guarded fix, the outcomes and the workflow template." },
        { anchor: "release-b-unit-jenkins", title: "Jenkins posts the unit-test result", text: "Jenkins posts the unit-test result: the stage, the report job, the credential, the body and GAOS's answers." },
        { anchor: "release-b-unit-short", title: "Tests that need a database skip under -short", text: "Tests that need a database or the network skip under go test -short, with a testing.Short() example." },
        { anchor: "failure", title: "When something is off", text: "No review card, 422 unassigned, a comment instead of changes, no fix planned." }
      ]
    },
    {
      id: "pull-requests", file: "integrations/pull-requests.html", title: "Pull requests",
      desc: "The back-office page that lists every open pull request tied to a task: where each kind comes from, what a row shows, how it is kept fresh, the settings and what it never does.",
      tags: ["integration", "pull request", "github", "auto-fix", "review", "qa tool", "back office"],
      sections: [
        { anchor: "kinds", title: "Where each kind comes from", text: "Auto-fix, review and QA-tool pull requests, and the task of each." },
        { anchor: "page", title: "The page", text: "Rows, tabs, filters, the drawer and how the page is kept fresh." },
        { anchor: "ai-queue", title: "The AI work queue", text: "Which reviews and unit tests an AI works on now, on which worker, what the others wait for, and the timeline button." },
        { anchor: "merge-write-back", title: "Merge write-back", text: "A merged pull request moves its task to merged: the mark and the frozen code at the merge, waiting for siblings, the outcomes, the one-time confirmation link and page, the 24-hour give-up and the Integrations row's merge state." },
        { anchor: "settings", title: "The settings", text: "automationRepos and allowedBases, and that a post replaces the configuration." },
        { anchor: "retarget", title: "Change the base branch", text: "The Retarget action: a new fix task and a new draft pull request against another allowed base." },
        { anchor: "never", title: "What it never does", text: "Merge, ready, close, build a link from a supplied URL." }
      ]
    },
    {
      id: "traffic", file: "integrations/traffic.html", title: "Traffic",
      desc: "The back-office Traffic page: the calls GAOS makes to other platforms and the calls made to it, edge and direct, masking, the direct-source summary, what it cannot see, the daily review and its states.",
      tags: ["integration", "traffic", "monitoring", "back office", "security", "edge"],
      sections: [
        { anchor: "recorded", title: "What is recorded", text: "Outbound and inbound records and what they never hold." },
        { anchor: "edge-direct", title: "Edge and direct", text: "The delivering hop, the four inbound kinds and their caps." },
        { anchor: "review", title: "The daily review", text: "At least daily, within the shortest kept span of Direct, other." }
      ]
    },
    {
      id: "autofix", file: "integrations/autofix.html", title: "Defect auto-fix",
      desc: "How GAOS triages a defect the QA tool reports and opens a draft pull request for an easy one: the nine steps, what easy means, the settings, the QA tool's route, the caps, the Auto-fix view and what GAOS never does.",
      tags: ["integration", "auto-fix", "defect", "triage", "github", "pull request", "qa tool"],
      sections: [
        { anchor: "steps", title: "What auto-fix does", text: "The nine steps from a reported defect to a draft pull request." },
        { anchor: "easy", title: "What easy means", text: "Validation, formatting and minimum-value fixes; medium and complex; the re-check." },
        { anchor: "settings", title: "The settings", text: "The admin list, the write token, the classic switch and the per-product configuration." },
        { anchor: "switches", title: "The switches", text: "Auto-fix and the unit-test creator, on or off per product; both off by default." },
        { anchor: "route", title: "The QA tool's route", text: "POST qa/defects: fields, limits and what a report does." },
        { anchor: "caps", title: "The caps", text: "Three files, 40 and 120 changed lines, daily dispatches, draft only." },
        { anchor: "view", title: "The Auto-fix view", text: "Tiles, table, filters and the detail drawer." },
        { anchor: "never", title: "What GAOS never does", text: "Ready, merge, run tests, bypass the switch." },
        { anchor: "failure", title: "When something fails", text: "Each block reason and what it does to the card." }
      ]
    },
    {
      id: "brain-town-consumer", file: "integrations/brain-town-consumer.html", title: "Brain Town reader",
      desc: "GAOS can pull the town's pull-request events: the six settings, the scope it declares, what the reader sees that the public stream hides, and how a lost event is replayed rather than dropped.",
      tags: ["integration", "brain town", "github", "pull request", "inbound", "agent"],
      sections: [
        { anchor: "why", title: "Why a reader and not the public stream", text: "The public stream masks a hidden product's real name and every title." },
        { anchor: "settings", title: "The six settings", text: "BRAIN_TOWN_CONSUMER_ENABLED, _URL, _TOKEN_FILE, _CURSOR_FILE, _TYPES and _KINDS." },
        { anchor: "scope", title: "The scope GAOS declares", text: "Owners, repositories, kinds and event types; filtered again by the products." },
        { anchor: "events", title: "What the reader sees", text: "The public frame's shape with an unmasked payload, plus productKey and orgLogin." },
        { anchor: "delivery", title: "Reading, losing and replaying", text: "A full channel replays; the cursor advances only after the hand-over." },
        { anchor: "enable", title: "Turn it on", text: "Register the scope, create the two files, redeploy with the switch." }
      ]
    },
    {
      id: "brain-town", file: "integrations/brain-town.html", title: "Brain Town feed",
      desc: "GAOS can push each committed task and product change to a public receiver, off by default: the four settings, what is sent, what a hidden product leaks, delivery and retries.",
      tags: ["integration", "brain town", "webhook", "outbound", "privacy"],
      sections: [
        { anchor: "settings", title: "The four settings", text: "BRAIN_TOWN_ENABLED, _URL, _TOKEN_FILE and _PUBLIC_PRODUCTS." },
        { anchor: "events", title: "What is sent", text: "The eight event types, their data, and the one not sent." },
        { anchor: "privacy", title: "What a hidden product leaks", text: "Nothing that names it: alias name, task id as title." },
        { anchor: "delivery", title: "Delivery", text: "Ordered, non-blocking, retried with the same id, one log line per failure." },
        { anchor: "enable", title: "Turn it on", text: "The token file, the redeploy line and the Integrations view." }
      ]
    },
    {
      id: "external-tasks-api", file: "integrations/external-tasks-api.html", title: "External tasks API",
      desc: "How an outside platform plans and follows GAOS work without signing in: a PR review, unit tests, an e2e automation or an e2e run, polled and, for a run, cancelled; with a markdown download.",
      tags: ["api", "tasks", "client", "pull request", "review", "unit test", "automation", "tutorial", "curl"],
      sections: [
        { anchor: "purpose", title: "What it is for", text: "The four kinds and who works each." },
        { anchor: "client", title: "Ask the operator for a client", text: "A client with the tasks capability and its bearer token." },
        { anchor: "create", title: "Create a PR review", text: "POST /api/v1/products/{id}/tasks, the body rules, 201 and adoption." },
        { anchor: "poll", title: "Poll it", text: "GET by task id or by externalId; reason held, blocked, failed." },
        { anchor: "kinds", title: "The other kinds", text: "Unit tests, an e2e automation, an e2e run and its cancel." },
        { anchor: "dispatch", title: "What dispatch answers", text: "scheduler, auto, operator, manual-review, qa-tool per runner mode." },
        { anchor: "policy-events", title: "Policy events", text: "POST and GET /api/v1/products/{id}/policy-events: a tracker card per policy change, its column, last change and read-only link." },
        { anchor: "policy-sync", title: "Policy sync (the worker)", text: "The deterministic worker (and its docs-app deploy step, the journey page and the milestones) that applies a policy card's severity and verifiers to the policy and documentation repositories: pull requests, merge, the GAOS_POLICY_SYNC_* variables, failure modes." },
        { anchor: "errors", title: "Errors", text: "Every status and code." },
        { anchor: "limits", title: "Limits", text: "One write in flight, the open and daily caps, one run per product, autorun." },
        { anchor: "troubleshooting", title: "Troubleshooting", text: "401, 403, a card left in Ready, held, a replay." }
      ]
    },
    {
      id: "task-tracker", file: "integrations/task-tracker.html", title: "Task tracker",
      desc: "A task tracker bound to a GAOS product through the task-tracker contract GAOS publishes: what a binding gives, the four methods, the rules a tracker follows, the merge write-back, the status classes, the connection profiles, the people directory and the Integrations block.",
      tags: ["integration", "task tracker", "contract", "grpc", "tls", "whatsapp", "third-party", "people", "profile"],
      sections: [
        { anchor: "what", title: "What a binding gives", text: "Task-code validation, test plan ready, routing by login, the write-back, the merge write-back and the directory; the only two changes GAOS makes to a task." },
        { anchor: "contract", title: "The contract", text: "gaos.tasktracker.v1.TaskTracker: ListPeople, GetTask, AddComment and RecordMerge, published as task-tracker-v1.proto." },
        { anchor: "rules", title: "The rules a tracker follows", text: "TLS and the pinned certificate, Basic auth, scope and NOT_FOUND, status codes, paging, evolution and trust." },
        { anchor: "classes", title: "How GAOS reads an answer", text: "ok, not found, invalid, unchecked, auth and unavailable; the breaker per connection and its blast radius." },
        { anchor: "profiles", title: "Connection profiles", text: "GAOS_TRACKERS_DIR: endpoint, ca.pem, credentials, products and the optional web base, installed by the deployer, never set from the back office." },
        { anchor: "binding", title: "The binding", text: "A connection and a tracker code per product, 422 and 409, the event, and when the link is ready." },
        { anchor: "people", title: "The people directory", text: "Per connection, in memory only, verified logins, usable numbers, the ext: alias." },
        { anchor: "writeback", title: "The note on the task", text: "The code read from the task: key, when the note is written and its limits." },
        { anchor: "record-merge", title: "Recording the merge", text: "RecordMerge: scope, assignee, merged only, the separate development-done grant, the nonce, the void and the replay clause, history, idempotence; how GAOS reads each answer and its own pause." },
        { anchor: "integrations", title: "The Integrations block", text: "Connections, bindings, people for admins, the merge write-back state and the chip rules." }
      ]
    },
    {
      id: "gitlab", file: "integrations/gitlab.html", title: "GitLab",
      desc: "A self-hosted GitLab as the second code host: the one host and its review token, project pinning, advisory reviews, the neutraliser, the Brain Town frame and what is not on GitLab yet.",
      tags: ["integration", "gitlab", "merge request", "review", "forge"],
      sections: [
        { anchor: "what", title: "What works on GitLab", text: "The reviewer, triager, test planner and e2e cards; the writes, unit checks and revision loop are not on GitLab yet." },
        { anchor: "settings", title: "The settings", text: "GAOS_GITLAB_HOST, GAOS_GITLAB_TOKEN_FILE, GAOS_GITLAB_CA_FILE and the reader's kinds." },
        { anchor: "repository", title: "The repository entry and its pin", text: "A path on the host, pinned to its project id; a rename onto the path is refused." },
        { anchor: "review", title: "The advisory review", text: "A note or an unresolved thread; never approve, resolve or merge; forks refused." },
        { anchor: "neutraliser", title: "Text GAOS sends to GitLab", text: "Quick actions, mentions and closing keywords neutralised." },
        { anchor: "brain-town", title: "The Brain Town frame", text: "data.gitlab: host, full path and project id, matched exactly." },
        { anchor: "troubleshooting", title: "Troubleshooting", text: "Disabled, Unusable, a merge request that plans nothing, project-id-changed." }
      ]
    },
    {
      id: "github-bot-account", file: "integrations/github-bot-account.html", title: "The GitHub bot account",
      desc: "Why GAOS posts on GitHub as a bot account of its own, why the bot reaches its repositories through one team, which repositories and which permission, and the step-by-step setup: account, team, two tokens, install and switchover.",
      tags: ["integration", "github", "bot", "token", "team", "machine user", "review", "auto-fix"],
      sections: [
        { anchor: "why", title: "Why a bot, not a person", text: "A person's token makes GAOS and the person one login: their name on every review, comment-only on their own pull requests, a confused revision loop, a single point of failure, a wrong audit trail." },
        { anchor: "choices", title: "The three ways, and the one chosen", text: "A person's token, a bot account (chosen, D-125, no code change) or a GitHub App (ghs_ tokens refused, no GET /user, hourly renewal: needs a release)." },
        { anchor: "why-team", title: "Why a team", text: "One team gaos-bot with Write: one invitation, one list of what the bot reaches, one call per new repository, offboarding in one step; the creator is removed." },
        { anchor: "which-repos", title: "Which repositories", text: "Every sibling repository of the product, not only the watched ones; check the list against the organisation first." },
        { anchor: "permission", title: "Which permission", text: "Write (push): branches, draft pull requests, labels, reviews; never Maintain or Admin; branch protection still applies." },
        { anchor: "tokens", title: "The two tokens", text: "Separate review and write tokens; classic repo scope with GAOS_AUTOFIX_ALLOW_CLASSIC=1, or fine-grained; an expiry date." },
        { anchor: "tutorial", title: "Step by step", text: "Account, repository list, team script, accept the invitation, two tokens, check them, a quiet moment, install in place, restart, verify, revoke the old tokens." },
        { anchor: "switchover", title: "The switchover", text: "Past reviews from the old login read as a person's; a review card posting at the change may post twice." },
        { anchor: "interim", title: "An existing shared account, for the interim", text: "D-126: an account the organisation already has, until the dedicated bot exists; check who uses it, its reach and its tokens' expiry; swap again later." },
        { anchor: "maintain", title: "Later: a new repository, rotation, offboarding", text: "Add or remove a repository from the team, rotate or revoke a token, a second instance, retire the bot." },
        { anchor: "troubleshooting", title: "Troubleshooting", text: "Token kind, mode 0600, classic refused, an editor that replaced the file, github-token, fine-grained approval." }
      ]
    },
    /* pustaka:insert — `pustaka new` adds entries above this marker */
  ]
});
