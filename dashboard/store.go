package main

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Store is the entire surface the handlers use. Two implementations: MemStore
// in store_mem.go and ArcadeStore in store_arcade.go, run against one
// conformance suite so the seam cannot rot.
//
// This file was written to say "THIS FILE DOES NOT CHANGE", and it did not --
// the whole ArcadeDB store landed against it untouched, which was the point of
// declaring the seam before it was needed. It changes here, once, for T-099:
// architecture §08 requires replay to go through a read-only handle rather than
// a flag, and a read-only handle is a thing the seam has to be able to express.
// readOnly below is that handle.
//
// It changes a second time, on 2026-08-22, for T-126: DispatchTask. The seam
// grows a method rather than the handlers growing a code path, for the reason
// the file was written around in the first place -- a dispatch emits events,
// and only a store may. Both changes are additive, and store_arcade.go needed
// one line for each.
//
// And a third time, on 2026-08-23, for M4.3. This one is not additive:
// ContextSlice([]string) becomes TaskContext(ContextView), and the replacement
// is the requirement rather than a tidy-up. D-6 says the slice sent to a model
// is frozen and stored per attempt; a []string cannot say whether it is the
// frozen one or a fresh guess at the same question, and a caller that cannot
// tell those apart will eventually present the guess as evidence. The return
// type carries Frozen because the distinction is the point. Runs is the other
// half, T-054: attempts are records now, and something has to be able to ask
// for them.
//
// Two rules the ArcadeDB implementation will need, and which are why the
// signatures look the way they do:
//
//   - Every method takes a context. That store talks HTTP to
//     http://arcadedb-master:2480 and must honour a deadline; retrofitting
//     contexts through a dozen handlers later is the kind of change that gets
//     half-done.
//
//   - Every mutation returns Result, not error alone. Architecture §09: "every
//     mutation returns either the new state or a rejection reason, never a bare
//     200." Result carries the changed state AND the events it emitted, so a
//     handler can render the fragment and its out-of-band chrome from one call
//     instead of reading back what it just wrote.
type Store interface {
	// The ai-manager switch (D-133): the recorded value, the change, and the live flag.
	AISwitch(ctx context.Context) (AISwitch, error)
	SetAISwitch(ctx context.Context, on bool, rev int, actor string) (Result, error)
	AIProfiles(ctx context.Context) ([]AIProfile, error)
	SaveAIProfile(ctx context.Context, p AIProfile, expectRev int, isUpdate bool, actor string) (Result, error)
	SetDefaultAIProfile(ctx context.Context, id string, actor string) (Result, error)
	DeleteAIProfile(ctx context.Context, id string, actor string) (Result, error)

	// Policy proposals (D-152, policyproposals.go): what the coding policies miss.
	PolicyProposals(ctx context.Context) ([]PolicyProposal, error)
	RecordPolicyGaps(ctx context.Context, productID, kind string, src policyGapSource, gaps []policyGap) ([]ProposalSeen, Result, error)
	AddPolicyProposal(ctx context.Context, p PolicyProposal, actor string) (Result, error)
	DecidePolicyProposal(ctx context.Context, id, action, value string, rev int, actor string) (Result, error)
	RedactPolicyProposal(ctx context.Context, id string, rev int, actor string) (Result, error)
	NumberPolicyProposal(ctx context.Context, id string, rev int, idx *policyIndex, series string, next bool, actor string) (Result, error)
	// What the posted reviews found (D-163, reviewtally.go). A save replaces the row with the same id.
	ReviewTallies(ctx context.Context) ([]ReviewTally, error)
	SaveReviewTallies(ctx context.Context, rows []ReviewTally) (Result, error)
	AIFlag() *atomic.Bool
	// Off for a failed boot check, and on again (D-142). In memory only.
	bootSwitchOff() bool
	bootSwitchOn() bool

	// Ready backs /healthz. MemStore always succeeds; ArcadeStore will issue
	// GET /api/v1/ready against the database and this handler stays untouched.
	Ready(ctx context.Context) error
	Kind() string // "memory" | "arcadedb"

	// ---- reads ----
	Snapshot(ctx context.Context) (Floor, error)
	Desk(ctx context.Context, idx int) (Desk, int, error)
	Agents(ctx context.Context) ([]Agent, error)
	Products(ctx context.Context) ([]Product, error)
	Master(ctx context.Context, productID string) (Master, error)
	Masters(ctx context.Context) ([]Master, error)
	// TaskContext answers GET /tasks/{id}/context: the frozen slice the desk's
	// most recent attempt was given, or -- when nothing has run -- the live
	// assembly, saying so. T-056, requirement D-6.
	TaskContext(ctx context.Context, deskIdx int) (ContextView, error)

	// Runs is one task's attempts, oldest first. T-054, D-5, BR-22.
	Runs(ctx context.Context, taskID string) ([]TaskRunRecord, error)

	Events(ctx context.Context) ([]Event, error)

	// Replay folds the floor back to the state at an event. The argument is an
	// event Seq; passing -1 returns to live.
	//
	// A Seq rather than an offset into Events() because the stream is unbounded
	// and append-only (BR-04) -- an offset names a different moment as soon as
	// anything is prepended to the caller's view of the slice, and the pill the
	// operator clicked has to stay the pill they get.
	Replay(ctx context.Context, eventSeq int) (Result, error)

	// ---- floor mutations ----

	// DispatchTask freezes a task packet, runs it through the pre-dispatch
	// egress pass, and dispatches what survives. T-126, T-127.
	//
	// It is on the seam rather than above it because it emits events, and the
	// store is the only thing that may. A refusal comes back as a Result with
	// a toast and a nil error, not as ErrRejected -- see the implementation for
	// why that is deliberate rather than sloppy.
	DispatchTask(ctx context.Context, idx int) (Result, error)

	ApproveTask(ctx context.Context, idx int) (Result, error)
	RetryTask(ctx context.Context, idx int) (Result, error)
	CancelTask(ctx context.Context, idx int) (Result, error)

	// ---- product master ----
	CreateProduct(ctx context.Context, d ProductDraft) (Result, error)
	UpdateBRD(ctx context.Context, productID string, b BRD) (Result, error)
	AddStory(ctx context.Context, productID string, s Story) (Result, error)
	AddDiagram(ctx context.Context, productID string, g Diagram) (Result, error)
	AddDecision(ctx context.Context, productID string, a Decision) (Result, error)

	// The Blueprint (D-058). SavePolicy adds or replaces a policy by key;
	// AddKnowledgeSource records a pinned repository; PublishBlueprint renders
	// the draft into an immutable version — and does nothing when the render is
	// unchanged, so one digest never names two versions.
	SavePolicy(ctx context.Context, productID string, p Policy) (Result, error)
	// SaveVendorPolicy replaces which AI vendors run the product's tasks
	// (M16, D-067). It takes effect at each task's next new session.
	SaveVendorPolicy(ctx context.Context, productID string, p VendorPolicy) (Result, error)
	AddKnowledgeSource(ctx context.Context, productID string, k KnowledgeSource) (Result, error)
	PublishBlueprint(ctx context.Context, productID string) (Result, error)
	// SyncBlueprint writes the latest published version into the product's
	// workspace, provisioning it first if needed (M14.4). Rejected without a
	// workspace gateway, without a published version, or when the egress
	// pass refuses the files.
	SyncBlueprint(ctx context.Context, productID string) (Result, error)

	// PlanPullRequestCards plans the cards a pull-request event needs (D-088).
	// It answers the ids of the cards it planned and the ids of the ones that
	// were already there -- a reader replays, and a replay must not open a
	// second card. The events ride in the Result.
	PlanPullRequestCards(ctx context.Context, productID string, ev PREvent) (planned []string, existing []string, res Result, err error)

	// The board (M14.6, board.go): a projection of the product's tasks, and a
	// move on it -- a request the task state machine may refuse (BR-43).
	Board(ctx context.Context, productID string) (Board, error)
	// BoardPage is the board cut to one page (D-095, board_page.go): the cards
	// that match q, w's depth per column, decorated only once chosen. BoardCard
	// is one card, decorated the same way. EventCount is how many events a
	// product has, for the Timeline tab's number, without a copy of the stream.
	BoardPage(ctx context.Context, productID string, q BoardQuery, w BoardWindow) (BoardPage, error)
	BoardCard(ctx context.Context, productID, taskID string) (BoardCard, error)
	EventCount(ctx context.Context, productID string) (int, error)
	// CardTiming is one card's timing history: its status segments, the
	// totals that partition its lead time, its attempts (D-081,
	// docs/designs/card-timing.md). ErrNotFound for an unknown card.
	CardTiming(ctx context.Context, productID, taskID string) (CardTiming, error)
	// AIProgress is where the card's latest AI turn is (D-153). It reads that one card.
	AIProgress(ctx context.Context, productID, taskID string) (AIProgress, error)
	// AIQueue is the AI work on the pull requests of these products (D-172, aiqueue.go).
	AIQueue(ctx context.Context, productIDs []string) (AIQueue, error)
	// PolicyTimeline is a policy card's journey, folded from its events (policy_timeline.go).
	PolicyTimeline(ctx context.Context, productID, taskID string) ([]TimelineStep, error)
	// PolicyCards are every product's policy cards, the newest first (policyevidence.go).
	PolicyCards(ctx context.Context) ([]PolicyCard, error)

	// A card's conversation, its archive and its prune (D-082,
	// docs/designs/conversations.md). Conversation and ArchivedConversations
	// read; ArchiveConversation and PruneConversations write.
	Conversation(ctx context.Context, productID, taskID string) (Conversation, error)
	ArchiveConversation(ctx context.Context, productID, taskID, actor string, archive bool) (Result, error)
	ArchivedConversations(ctx context.Context) (ArchiveView, error)
	PruneConversations(ctx context.Context, actor string, cards []CardRef) (Result, error)
	MoveCard(ctx context.Context, productID, taskID string, m CardMove) (Result, error)
	// SetTaskLabel changes a card's label and emits TaskLabeled (D-088).
	SetTaskLabel(ctx context.Context, productID, taskID, label, actor string) (Result, error)
	// HoldReview sets pr-review:needs-manual and why (a secret, or a posted review) in one
	// event; FinishMergedReviews finishes REVIEW review cards whose pull request
	// merged (docs/designs/gaos-external-tasks-and-pr-bundles.md §3.1).
	HoldReview(ctx context.Context, productID, taskID, reason string) (Result, error)
	FinishMergedReviews(ctx context.Context) (Result, error)
	// The card cap (D-120, prcap.go): the count, the mark of a refused pull request, and the
	// poller's cancel of a merged pull request's blocked e2e card.
	OpenPRCards(ctx context.Context, productID string) (int, error)
	ClearCapSkipped(ctx context.Context, productID, repo string, n int) (Result, error)
	CancelMergedBlockedE2E(ctx context.Context) (Result, error)
	// The external-tasks API (D-099, api_cards.go): the lookup and the read are reads;
	// adoption, planning, cancel and the unattended start are writes.
	APICardLookup(ctx context.Context, productID string, in APICardIn) (TaskRecord, APILookup, error)
	AdoptAPICard(ctx context.Context, productID, taskID string, in APICardIn) (TaskRecord, Result, error)
	PlanAPICard(ctx context.Context, productID string, in APICardIn, now int64) (TaskRecord, bool, Result, error)
	APICardGet(ctx context.Context, productID, taskID, externalID, client string) (TaskRecord, error)
	// Policy events (api_policy.go): a tracker-only card per policy change.
	PlanPolicyCard(ctx context.Context, productID string, in PolicyEventIn, now int64) (TaskRecord, bool, Result, error)
	PolicyCardGet(ctx context.Context, productID, externalID, client string) (TaskRecord, int64, error)
	// The policy-sync worker's three writes (policysync.go): claim the one eligible card, note a step,
	// close the run. Persisted like every other mutation.
	PolicySyncClaim(ctx context.Context) (TaskRecord, Result, bool, error)
	PolicySyncNote(ctx context.Context, taskID, text string) (Result, error)
	PolicySyncFinish(ctx context.Context, taskID string, out psOutcome) (Result, error)
	APICardCancel(ctx context.Context, productID, taskID, client string) (Result, error)
	APIAutoDispatch(ctx context.Context, productID, taskID string) (Result, error)
	// ReadyReviewCard readies a planned reviewer card on a person's request (D-143).
	ReadyReviewCard(ctx context.Context, productID, taskID, actor string) (Result, error)
	// PR bundles (D-100, bundles.go): the template's facts and key rules on a row, the alert's
	// record, and a bundle's one test-planner card.
	ApplyBundleLinks(ctx context.Context, productID, key string, tmpl prTemplate, now int64) (PullRequest, Result, error)
	SetPRAlerted(ctx context.Context, productID, key, alert string) (Result, error)
	PlanBundleCard(ctx context.Context, productID, bundleKey string, members int) (TaskRecord, bool, Result, error)
	// SetPRCardReason rewrites the reason of a BLOCKED pull-request card and moves nothing (D-111
	// §7.5: the automation planner's outcome on the e2e card it was planned for).
	SetPRCardReason(ctx context.Context, productID, taskID, reason string) (Result, error)
	// PlanAutomationPlanner plans the automation planner's card for one source (D-111).
	PlanAutomationPlanner(ctx context.Context, productID, source, title string, now int64) (TaskRecord, bool, Result, error)
	// PRCards are a product's pull-request cards (those carrying a dedup key), as
	// copies: the QA-job runner reads their status, labels and reason (D-088).
	PRCards(ctx context.Context, productID string) ([]TaskRecord, error)
	// Defects and auto-fix (D-091, defects.go, defecttriage.go). Every write is
	// one transaction: the record, its cards and its events together.
	ReportDefects(ctx context.Context, productID string, in DefectReportIn) (DefectReportOut, Result, error)
	Defects(ctx context.Context, productID string) ([]Defect, error)
	DefectByKey(ctx context.Context, productID, key string) (Defect, error)
	SetDefectContext(ctx context.Context, productID, key string, c DefectContext) (Result, error)
	ResolveTriage(ctx context.Context, productID, taskID string, v TriageVerdict) (Result, error)
	CloseDefect(ctx context.Context, productID, ref, actor string, admin bool) (Result, error)
	FixPRs(ctx context.Context, productID string) ([]FixPR, error)
	UpsertFixPR(ctx context.Context, f FixPR) (Result, error)
	// AutoDispatch dispatches one READY defect card behind the product's switch and
	// caps (autofix.go); OpenFixPR records a draft pull request and ends its card.
	AutoDispatch(ctx context.Context, productID, taskID string) (Result, error)
	OpenFixPR(ctx context.Context, productID, taskID string, f FixPR) (Result, error)
	// AdvanceFixPR and ExpireExcerpts are the poller's writes (fixprpoll.go).
	AdvanceFixPR(ctx context.Context, productID string, f FixPR) (Result, error)
	// CloseFixPR records that GAOS closed a replaced or duplicate fix pull request on
	// GitHub (D-108); it re-checks the finding under the lock and never moves the defect.
	CloseFixPR(ctx context.Context, productID, fixPRID, rule, actor string) (Result, error)
	// The Pull requests page's rows (pullrequests.go, D-092): review and QA-tool pull requests.
	PullRequests(ctx context.Context, productID string) ([]PullRequest, error)
	UpsertPullRequest(ctx context.Context, p PullRequest) (Result, error)
	AdvancePullRequest(ctx context.Context, productID, key string, f PRFields) (Result, error)
	// SetPRSize records a new measurement of a pull request (D-168).
	SetPRSize(ctx context.Context, productID, key string, z prSize) (Result, error)
	// NoteAddedLabels records labels GAOS put on a pull request (D-158, ailabels.go).
	NoteAddedLabels(ctx context.Context, productID, key string, names []string) (Result, error)
	PrunePullRequests(ctx context.Context, finalBefore int64) (Result, error)
	// The merge write-back (D-132 §5.3, mergewriteback.go): a compare-and-set patch of one review
	// row's merge state, the confirmation lookup by token hash, and the one use of a confirmation.
	SetMergeState(ctx context.Context, productID, key string, p MergePatch) (Result, error)
	MergeConfirmByHash(ctx context.Context, hash string) (PullRequest, error)
	UseMergeConfirm(ctx context.Context, hash, action string, now time.Time) (PullRequest, ConfirmState, Result, error)
	// BackfillReviewRows writes the rows of review cards that already exist (once, at boot).
	BackfillReviewRows(ctx context.Context) (Result, error)
	// MigrateBundleKeys moves unplanned bundles off a key prefix GAOS no longer issues (D-118 §7);
	// skipped are the keys whose task: target is already planned. Once, at boot.
	MigrateBundleKeys(ctx context.Context) (res Result, skipped []string, err error)
	// RetargetFixPR changes the base of an open fix pull request by raising the defect's generation
	// and planning a fix card against the new base (retarget.go, D-092).
	RetargetFixPR(ctx context.Context, productID, fixPRID, base, actor string, tokens forgeTokens) (Result, error)
	ExpireExcerpts(ctx context.Context, now int64) (Result, error)
	AutoFixOf(ctx context.Context, productID string) (AutoFix, error)
	SetAutoFix(ctx context.Context, productID string, a AutoFix, actor string, tokens forgeTokens) (Result, error)
	// SetAssigned saves (set) or resets the agents assigned to a product (D-102, assign.go).
	SetAssigned(ctx context.Context, productID string, agentIDs []string, set bool, actor string) (Result, error)
	// SetThirdParty saves a product's binding of one third-party kind (D-104, thirdparty.go).
	SetThirdParty(ctx context.Context, productID string, link ThirdPartyLink, actor string) (Result, error)
	// SetRepoKinds replaces a product's repository kinds and sets its two Release B switches (D-103).
	SetRepoKinds(ctx context.Context, productID string, kinds map[string]string, staging, autoMerge bool, actor string) (Result, error)
	// SetRepoKind sets the kind of one repository and touches nothing else (D-140).
	SetRepoKind(ctx context.Context, productID, entry, kind, actor string) (Result, error)
	// SetRepoReview switches the AI review of one linked repository (D-165).
	SetRepoReview(ctx context.Context, productID, entry string, on bool, actor string) (Result, error)
	// SetRepoLinked links or unlinks one repository of a product (D-127); pin is the GitLab
	// project id read at link time (0 for GitHub and for an unlink). check is the first
	// verified state, stored in the same mutation on a link (D-139); nil on an unlink.
	SetRepoLinked(ctx context.Context, productID, entry string, linked bool, pin int64, check *RepoCheck, actor string) (Result, error)
	// SetRepoCheck records what a re-check of one linked repository found (D-139). It always
	// returns the master, and emits one RecordUpdated event.
	SetRepoCheck(ctx context.Context, productID, entry string, c RepoCheck, actor string) (Result, error)
	// PinGitLabProject pins a GitLab entry of a product to its project id (D-114): it
	// writes only when no id is pinned; another id already pinned is ErrProjectPinned.
	PinGitLabProject(ctx context.Context, productID, entry string, id int64) (Result, error)
	// PlanStagingCards is the staging callback's planner (D-103 §3.1).
	PlanStagingCards(ctx context.Context, productID string, ev PREvent) (planned, existing []string, creates int, res Result, err error)
	// Review defects (D-102, reviewdefect.go).
	ReviewPlanRefusal(ctx context.Context, productID, repo, branch string) string
	PlanReviewDefect(ctx context.Context, productID string, in ReviewDefectIn) (Result, error)
	CloseReviewDefect(ctx context.Context, productID, key, rule string) (Result, error)
	// The revision loop (D-112, prrevision.go).
	RevisionRefusal(ctx context.Context, productID, repo string, n int) string
	HandledReviews(ctx context.Context, productID, repo string, n int) (map[int64]bool, error)
	PlanRevision(ctx context.Context, productID string, in RevisionIn) (Result, error)
	OpenRevision(ctx context.Context, productID, taskID string, f FixPR) (Result, error)
	PlanReReview(ctx context.Context, productID, owner, repo string, n, k int) (string, Result, error)
	// The reviews a label asks for (D-158, rereview.go): why one waits, its card, and the end of the review
	// cards it replaces.
	RequestedReviewWait(ctx context.Context, productID, repo string, n, round int, agent bool) string
	PlanRequestedReview(ctx context.Context, productID, owner, repo string, n, round int, agent bool) (string, Result, error)
	FinishReReviewed(ctx context.Context, productID, repo string, n, round int) (Result, error)
	// Unit checks (D-105, unitchecks.go, unitdefect.go): the setting, the watches of
	// merge commits whose check GAOS awaits, and the notices' bookkeeping.
	SetUnitChecks(ctx context.Context, productID string, u UnitChecks, actor string) (Result, error)
	// The agents' switches (D-151, agentswitch.go).
	SetAutoFixEnabled(ctx context.Context, productID string, on bool, actor string, tokens forgeTokens) (Result, error)
	SetUnitTestAgent(ctx context.Context, productID string, on bool, actor string) (Result, error)
	PlantUnitWatch(ctx context.Context, productID string, w UnitWatch) (Result, error)
	DelayUnitWatch(ctx context.Context, key string, nextAt int64, tries, reads int) (Result, error)
	UnitWatches(ctx context.Context, productID string) ([]UnitWatch, error)
	PruneUnitWatches(ctx context.Context, before int64) (Result, error)
	MarkUnitNotice(ctx context.Context, productID, key, which string) (Result, error)
	// FinishUnitWatch ends a watch and, in the same transaction, files its failure or
	// applies its pass (unitdefect.go).
	FinishUnitWatch(ctx context.Context, key, outcome string, in *UnitDefectIn, pass *UnitPassIn) (Result, error)
	// D-106: a Jenkins-posted result. UnitWatch reads one watch by key;
	// FinishUnitWatchFrom is FinishUnitWatch with the posted facts (and the late
	// re-finish over no-ci); MarkUnitWatchConflict records the one conflict notice.
	UnitWatch(ctx context.Context, key string) (UnitWatch, bool, error)
	FinishUnitWatchFrom(ctx context.Context, key, outcome string, in *UnitDefectIn, pass *UnitPassIn, from UnitPosted) (Result, error)
	MarkUnitWatchConflict(ctx context.Context, key string) (Result, error)
	// The contact registry and the one event a notification leaves (D-088).
	ListContacts(ctx context.Context) ([]Contact, error)
	UpsertContact(ctx context.Context, c Contact, actor string) (Result, error)
	DeleteContact(ctx context.Context, productID, login, actor string) (Result, error)
	RecordNotification(ctx context.Context, productID, alias, kind, outcome string) (Result, error)
	// The notification bell (D-128, bell.go). RaiseNotice records one NoticeRaised;
	// ErrNotFound for a product that does not exist. Notices is the newest first,
	// at most limit, across all products. NoticesAfter is how many notices have a
	// seq greater than seq, the highest notice seq (0: none) and the stream's epoch.
	RaiseNotice(ctx context.Context, productID string, n NoticeIn) (Result, error)
	Notices(ctx context.Context, limit int) ([]Notice, error)
	NoticesAfter(ctx context.Context, seq int) (n, highest int, epoch string, err error)
	// Cleaning up the page (D-173, D-175, bell_clear.go). ClearNotices deletes; it writes nothing and
	// answers errNoticesChanged when c.Count is not what matches.
	CountNotices(ctx context.Context, c NoticeClear) (match, total int, err error)
	LastNoticeClear(ctx context.Context) (NoticeCleared, bool, error)
	ClearNotices(ctx context.Context, c NoticeClear, actor string) (Result, error)
	// ResolvePRCard moves a pull-request card to DONE or FAILED with a reason
	// (D-088): the outcome of the review post or of a QA-tool job.
	ResolvePRCard(ctx context.Context, productID, taskID, to, reason string) (Result, error)
	// SendBackDesign sends the design a review blocked back to its author
	// (D-084); actor is the signed-in account. SendBackSheet is the same
	// check, read-only, for the sheet. ErrNotFound for a card of no product.
	SendBackDesign(ctx context.Context, productID, reviewTaskID, actor string, triage []FindingTriage) (Result, error)
	SendBackSheet(ctx context.Context, productID, reviewTaskID string) (SendBackView, error)
	Inject(ctx context.Context, productID string) (Result, error)

	// "Needs you" (M15, questions.go): the agents waiting on the operator, one
	// product's or ("") all, and the answer that puts a task back in the queue.
	OpenQuestions(ctx context.Context, productID string) ([]Question, error)
	AnswerQuestion(ctx context.Context, productID, taskID string, choice int, text string, by AnswerSource) (Result, error)
	// RecentAnswers is the inbox's "Answered recently" list (D-083), newest first.
	RecentAnswers(ctx context.Context, productID string, limit int) ([]RecentAnswer, error)
	// ExpireQuestions closes the questions that outlived their session
	// (D-066); main.go sweeps it once a minute.
	ExpireQuestions(ctx context.Context, now int64) (Result, error)

	// The QA tool's questions (external_inbox.go, D-078): items of the inbox
	// that belong to no task. Their Results carry no Floor. AskExternal is
	// idempotent on (product, externalId) and reports whether it created the
	// item; ExternalPending and RecordExternalDelivery are the answer
	// webhook's half (inbox_worker.go).
	AskExternal(ctx context.Context, productID string, in ExternalAsk) (ExternalItem, bool, Result, error)
	ExternalGet(ctx context.Context, productID, externalID string) (ExternalItem, error)
	AnswerExternal(ctx context.Context, productID, externalID string, in ExternalAnswer) (Result, error)
	ExternalPending(ctx context.Context) ([]ExternalItem, error)
	RecordExternalDelivery(ctx context.Context, productID, externalID string, attempt int, outcome, reason string, at int64) (Result, error)

	// The QA catalog (qacatalog.go, D-072). The three writes carry NO floor in
	// their Result: the catalog is not part of the floor, and a write that
	// carried one would save a replayed past over the live desks (BR-20).
	QaCases(ctx context.Context, productID string, q QaQuery) (QaPage, error)
	QaSummary(ctx context.Context, productID string) (QaSummary, error)
	QaImport(ctx context.Context, productID string, in QaImportIn) (QaImportOut, Result, error)
	QaApplyResults(ctx context.Context, productID string, in QaResultsIn) (QaResultsOut, Result, error)
	// QaCreate is the QA tools' create-only door (design §4.12): new cases and new
	// epics. It makes no card (D-167).
	QaCreate(ctx context.Context, productID string, in QaCreateIn) (QaCreateOut, Result, error)
	// QaRecordSync records what one direction of the outbound sync did.
	QaRecordSync(ctx context.Context, productID, dir string, side QaSyncSide) (Result, error)

	// ---- planning ----
	// PlanWorkflow is pure: it reads the master and returns a task graph without
	// writing anything. No route calls it or CreateWorkflow any more (D-167).
	PlanWorkflow(ctx context.Context, d WorkflowDraft) ([]PlanTask, error)
	CreateWorkflow(ctx context.Context, d WorkflowDraft, plan []PlanTask) (Result, error)
	// SeatDesks and CancelCardsWithoutRepo are the start's (norepo.go, D-167): a desk for every
	// product that has none, and the cancel of the old cards with no repository. left names the
	// workflows it did not touch because one of their cards is in work.
	SeatDesks(ctx context.Context) (Result, error)
	CancelCardsWithoutRepo(ctx context.Context) (left []string, res Result, err error)
}

// Result is what a mutation gives back: enough to render the changed fragment
// and the out-of-band chrome in one response.
//
// NewEvents is only the events THIS call emitted, not the whole stream. The
// timeline appends them with hx-swap-oob="beforeend"; re-sending all 160 pills
// on every tick would both waste the bandwidth and reset the track's scroll
// position, which is how you lose the place you were looking at.
type Result struct {
	Floor     Floor
	Master    *Master
	NewEvents []Event
	Toast     string

	// QaCases are the catalog cases this mutation changed; ArcadeStore writes
	// them in the same transaction as the events.
	QaCases []QaCase

	// AISwitch is the ai-manager switch when this mutation changed it (D-133).
	AISwitch *AISwitch
	// AIProfiles are the AI profile rows saved by this mutation (docs/designs/ai-profiles.md).
	AIProfiles      []AIProfile
	DeleteAIProfile string
	// PolicyProposals are the policy proposal rows this mutation changed (D-152).
	PolicyProposals []PolicyProposal
	// ReviewTallies are the review rows this mutation saved (D-163).
	ReviewTallies []ReviewTally

	// Contacts are registry changes ArcadeStore writes in the same transaction
	// (D-088). They never ride an event.
	Contacts []ContactOp

	// Defects and FixPRs are the records a defect mutation changed (D-091);
	// ArcadeStore writes them in the same transaction.
	Defects []Defect
	FixPRs  []FixPR

	// PullRequests are the rows a mutation changed and PullRequestDeletes the keys it removed
	// (pullrequests.go); ArcadeStore writes them in the same transaction.
	PullRequests       []PullRequest
	PullRequestDeletes []string

	// UnitWatches are the watches a mutation changed and UnitWatchDeletes the keys it
	// pruned (D-105); ArcadeStore writes them in the same transaction. UnitNew and
	// UnitReopened say a held unit card was planned; UnitMarked that a held defect's
	// check passed, UnitClosed that a pass closed a released one. Never persisted.
	UnitWatches      []UnitWatch
	UnitWatchDeletes []string
	UnitNew          bool
	UnitReopened     bool
	UnitMarked       bool
	UnitClosed       bool

	// Capped: PlanPullRequestCards committed its moot moves but the cap refused
	// the new cards (design gaos-external-tasks-and-pr-bundles §3.1).
	Capped bool

	// Skipped says why a planner planned less than it was asked to, when that is
	// not an error (D-102): "unassigned:<roles>" or "own-fix". Never persisted.
	Skipped string

	// NoticeDeletes are the seqs of the notices a clean-up deletes (D-175), in the transaction of its event.
	NoticeDeletes []int

	// inject asks ArcadeStore to write Master's subgraph first (Inject).
	inject bool
}

// Sentinel errors. ErrRejected is the "rejection reason" half of the §09 rule:
// a mutation that will not happen says why, in a form the handler can turn into
// a toast rather than a 500.
var (
	ErrNotFound = errors.New("not found")
	ErrRejected = errors.New("rejected")
)

// reject builds an ErrRejected carrying a human-readable reason.
func reject(reason string) error {
	return &rejection{reason: reason}
}

type rejection struct{ reason string }

func (r *rejection) Error() string { return r.reason }
func (r *rejection) Is(target error) bool {
	return target == ErrRejected
}

// NotReadyError is BR-07's refusal: the planner declines a record below
// PlanFloor and hands back what is missing. It satisfies ErrRejected, so every
// handler that already turns a rejection into a toast keeps working unchanged --
// but it carries the list too, because a refusal that does not say what is
// missing is a dead end (B-3), and the caller should not have to re-score the
// record to find out.
type NotReadyError struct {
	ProductID string
	Score     int
	Band      string
	Missing   []string
}

func (e *NotReadyError) Error() string {
	return fmt.Sprintf("readiness %d (%s) is below the planning floor of %d — %d signal(s) missing",
		e.Score, e.Band, PlanFloor, len(e.Missing))
}
func (e *NotReadyError) Is(target error) bool { return target == ErrRejected }

// ---------- the read-only handle ----------

// readOnly wraps a Store and refuses every mutation on it. T-099, and BR-20.
//
// Architecture §08 is unusually specific about why this exists rather than a
// boolean: "route replay through a read-only store handle rather than a flag
// someone can forget to check -- a flag will eventually be forgotten and will
// overwrite live state with a historical one."
//
// So this is not a check, it is a type. A handler holding a readOnly cannot
// approve a task by forgetting anything, because the method it would call is not
// the store's. Reads pass straight through, including Replay itself: moving the
// cursor is how you look at a different moment, and looking is what this handle
// is for. Focus passes through for the same reason -- the inspector follows the
// scrub, and neither writes an event.
//
// The wrapped store is still the live one. readOnly narrows what a caller can
// do with it; it does not copy or freeze anything, which is what makes it cheap
// enough to hand out per request.
type readOnly struct{ Store }

// replayRefusal is the one sentence every refused mutation gives back. Written
// once so the reason an operator sees is the same wherever they hit it.
const replayRefusal = "The floor is in replay. Return to live before changing anything."

func (readOnly) DispatchTask(context.Context, int) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) ApproveTask(context.Context, int) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) RetryTask(context.Context, int) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) CancelTask(context.Context, int) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) CreateProduct(context.Context, ProductDraft) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) UpdateBRD(context.Context, string, BRD) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AddStory(context.Context, string, Story) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AddDiagram(context.Context, string, Diagram) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AddDecision(context.Context, string, Decision) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SavePolicy(context.Context, string, Policy) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AddKnowledgeSource(context.Context, string, KnowledgeSource) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PublishBlueprint(context.Context, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) ArchiveConversation(context.Context, string, string, string, bool) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PruneConversations(context.Context, string, []CardRef) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetTaskLabel(context.Context, string, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) HoldReview(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) FinishMergedReviews(context.Context) (Result, error) { return Result{}, nil }
func (readOnly) AdoptAPICard(context.Context, string, string, APICardIn) (TaskRecord, Result, error) {
	return TaskRecord{}, Result{}, reject(replayRefusal)
}
func (readOnly) PlanAPICard(context.Context, string, APICardIn, int64) (TaskRecord, bool, Result, error) {
	return TaskRecord{}, false, Result{}, reject(replayRefusal)
}
func (readOnly) PlanPolicyCard(context.Context, string, PolicyEventIn, int64) (TaskRecord, bool, Result, error) {
	return TaskRecord{}, false, Result{}, reject(replayRefusal)
}
func (readOnly) PolicySyncClaim(context.Context) (TaskRecord, Result, bool, error) {
	return TaskRecord{}, Result{}, false, nil
}
func (readOnly) PolicySyncNote(context.Context, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PolicySyncFinish(context.Context, string, psOutcome) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PolicyCardGet(context.Context, string, string, string) (TaskRecord, int64, error) {
	return TaskRecord{}, 0, ErrNotFound
}
func (readOnly) APICardCancel(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) APIAutoDispatch(context.Context, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) ApplyBundleLinks(context.Context, string, string, prTemplate, int64) (PullRequest, Result, error) {
	return PullRequest{}, Result{}, reject(replayRefusal)
}
func (readOnly) SetPRAlerted(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PlanBundleCard(context.Context, string, string, int) (TaskRecord, bool, Result, error) {
	return TaskRecord{}, false, Result{}, reject(replayRefusal)
}
func (readOnly) SetPRCardReason(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PlanAutomationPlanner(context.Context, string, string, string, int64) (TaskRecord, bool, Result, error) {
	return TaskRecord{}, false, Result{}, reject(replayRefusal)
}
func (readOnly) ResolvePRCard(context.Context, string, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) UpsertContact(context.Context, Contact, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) DeleteContact(context.Context, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) RecordNotification(context.Context, string, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) RaiseNotice(context.Context, string, NoticeIn) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) MoveCard(context.Context, string, string, CardMove) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SendBackDesign(context.Context, string, string, string, []FindingTriage) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AnswerQuestion(context.Context, string, string, int, string, AnswerSource) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) ExpireQuestions(context.Context, int64) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) AskExternal(context.Context, string, ExternalAsk) (ExternalItem, bool, Result, error) {
	return ExternalItem{}, false, Result{}, reject(replayRefusal)
}
func (readOnly) AnswerExternal(context.Context, string, string, ExternalAnswer) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) RecordExternalDelivery(context.Context, string, string, int, string, string, int64) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SyncBlueprint(context.Context, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) Inject(context.Context, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) CreateWorkflow(context.Context, WorkflowDraft, []PlanTask) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) QaImport(context.Context, string, QaImportIn) (QaImportOut, Result, error) {
	return QaImportOut{}, Result{}, reject(replayRefusal)
}
func (readOnly) QaApplyResults(context.Context, string, QaResultsIn) (QaResultsOut, Result, error) {
	return QaResultsOut{}, Result{}, reject(replayRefusal)
}
func (readOnly) QaRecordSync(context.Context, string, string, QaSyncSide) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) QaCreate(context.Context, string, QaCreateIn) (QaCreateOut, Result, error) {
	return QaCreateOut{}, Result{}, reject(replayRefusal)
}

func (readOnly) ReportDefects(context.Context, string, DefectReportIn) (DefectReportOut, Result, error) {
	return DefectReportOut{}, Result{}, reject(replayRefusal)
}
func (readOnly) SetDefectContext(context.Context, string, string, DefectContext) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) ResolveTriage(context.Context, string, string, TriageVerdict) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) CloseDefect(context.Context, string, string, string, bool) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) UpsertFixPR(context.Context, FixPR) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetAutoFix(context.Context, string, AutoFix, string, forgeTokens) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetAssigned(context.Context, string, []string, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetThirdParty(context.Context, string, ThirdPartyLink, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetRepoKinds(context.Context, string, map[string]string, bool, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetRepoKind(context.Context, string, string, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetRepoLinked(context.Context, string, string, bool, int64, *RepoCheck, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) SetRepoCheck(context.Context, string, string, RepoCheck, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PinGitLabProject(context.Context, string, string, int64) (Result, error) {
	return Result{}, reject(replayRefusal)
}
func (readOnly) PlanStagingCards(context.Context, string, PREvent) ([]string, []string, int, Result, error) {
	return nil, nil, 0, Result{}, reject(replayRefusal)
}
