I reviewed `docs/designs/policy-proposals.md` (revision 1) against the rubric, the registers and the code it cites. File paths in the findings are relative to `the worktree`.

### The proposal notice goes to a pull request commit author, not the group - Severity: Blocker
- Affected scope: §5 "The notice"; §2; §8 change list
- Finding: The design says that adding `policy:proposal` to the list at `contacts.go:99` sends the notice to the bell and the group, and "never the pull request's author". The code does otherwise.
  - `notifier.Notify` calls `route`, then `whoFor` (`dashboard/notify.go:132-190`).
  - For a pull-request card whose kind does not start with `review:`, `pr:` or `automation:`, `whoFor` returns the first commit author (`notify.go:186-187`).
  - That is normally the developer, so the text §2 withholds from them reaches them.
  - `dashboard/notify.go` is not in the change list, and no test checks the recipient.
- Recommendation: State the recipient as a rule: the group, or the default recipient and then the group. Add `dashboard/notify.go` with the exact `whoFor` branch, for example beside the `e2e:approval` case at line 135. Add a routing assertion to a named test case, and say whether BR-68 is amended.

### A lost context leaves a proposal with no `kind` - Severity: Major
- Affected scope: §4 "Where it runs", steps 2 and 5; §5 (`kind`, `RecordPolicyGaps`); TC-1307
- Finding: `splitUncovered` also runs when the context is lost, and `[GENERAL]` high or critical findings become gaps. `PolicyKind` lives only in that lost `prContext`, yet `kind` must be `be`, `fe` or `auto`, and title matching depends on it. One engineer would drop the gap, another would store an empty kind, and a third would recompute it. The occurrence's `head` is lost too.
- Recommendation: Choose one, such as recomputing the kind with `repoKind` and `policyKindFor` from the card's repository and role. Say what happens when that returns "", and assert the stored kind in TC-1307.

### The contract contradicts itself on prompt injection - Severity: Major
- Affected scope: §3; §10, second risk
- Finding: The contract tells the reviewer that instructions inside a pull request are "itself a finding (severity high)" (`dashboard/prreview.go:312-315`). The new rule reports only broken catalog policies, plus `[GENERAL]` for a bug no policy covers. An injection finding would normally have no policy, so it would become `[GENERAL]`, leave the pull request, stop requesting changes and be filed as a "policy proposal". The baseline "Always check authorisation, injection and secrets" (`prreview.go:914`) raises the same question. The design mentions neither.
- Recommendation: Decide whether an injection finding is an exception that still holds the card, or is recorded as a proposal like any other gap. Write the resulting contract text, and add a test case.

### How a gap is read from a finding is not specified - Severity: Major
- Affected scope: §3 (the three lines); §4 (`policyGap`); §5 (`title`, `rule`, `scope`, `finding`, `example`); TC-1305
- Finding: `policyGap` has no field list and the parsing rules are missing. These are open:
  - whether labels match regardless of case, indentation, list markers or bold;
  - whether a two-sentence `Aturan:` may wrap onto a second line;
  - whether labels inside a code fence count;
  - whether `finding` holds the whole item or the item without the three lines and the fence;
  - whether `example` is the first fence, and with or without its fence lines.

  The SHA-256 replay key covers "the finding's text", so it depends on the same choice.
- Recommendation: Give the struct, the label pattern, where each value ends, and the exact text of `finding`, `example` and the hash input. Include one worked example.

### An untagged kept finding inherits the severity of a removed one - Severity: Major
- Affected scope: §4, the paragraph on `kept.Severity`
- Finding: `kept.Severity` falls back to "the review's own when a kept finding has no tag". The review's own severity is the worst finding, which may be the uncovered critical one just removed. `validatePolicyReview` does not require a tag, so an untagged minor finding can still request changes, hold the card and send the alert. That is problem 3 of §1.
- Recommendation: Use the cited policy's `violation_severity` from the catalog, or a fixed level, for an untagged kept finding. Add the case to TC-1302.

### The policy draft uses the wrong id prefix for automation policies - Severity: Major
- Affected scope: §6 "Policy draft"
- Finding: The design sets the prefix to `GO`, `FE` or `AUTO` by kind. The reviewer contract uses `AT-XXX` and `AT-701` for the `auto` catalog (`dashboard/prreview.go:188-201`). The operator would copy a heading in the wrong series into the policy repository, and `^[A-Z]{2,6}-[0-9]{3}$` would accept it.
- Recommendation: Use `AT`, derived from `policyShapes`. Say whether `add` must also check that the prefix matches the proposal's kind.

### Fifty rows a page contradicts D-097 - Severity: Major
- Affected scope: §6 "List"
- Finding: D-097 sets ten rows a page for data tables. The Pull requests page that §6 copies uses `tablePageSize = 10` (`dashboard/pager.go:15`, `prview.go:435`).
- Recommendation: Use `tablePageSize`, or record in D-149 that D-097 is amended and why.

### The change list misses files that existing checks will fail on - Severity: Major
- Affected scope: §8 change table
- Finding: The table cannot serve as a write allowlist.
  - `landing-page/index.html:153` prints 37 vertex types and 80 graph types. `deploy/check-stacks.sh:471-483` compares both with the schema, so they must become 38 and 81. The check counts the supertype, hence 37 and not 36.
  - `dashboard/urls_test.go:233` requires exactly 15 page patterns, and the new view makes 16.
  - `dashboard/schema_test.go` is named in §5 but not in the table.
  - `dashboard/store_mem.go` holds the projection's maps (`aiProfiles` is at line 69) and is missing.
  - No test file is named for any of the 13 tests.
- Recommendation: Add these files with their exact new values, name the test file for each case, and add `pustaka/docs/architecture/graph.html` or list it as a non-goal.

### The backtest change breaks TC-1291 and weakens `forbid` - Severity: Major
- Affected scope: §7; TC-1314
- Finding: TC-1291 expects the uncatalogued ids `GO-777` and `GO-5` to be scored as `forbidden` and `other` (`dashboard/reviewbacktest_test.go:84-85`; its catalog holds only `GO-1`). After `splitUncovered` neither id reaches `kept`, so both rows fail. A `forbid` entry outside the catalog also stops failing a reply without any message. It is also open what an absent `gaps` means, since it could be "no limit" or 0.
- Recommendation: State that TC-1291 is amended and how. Decide whether `forbid` is checked before or after the split, and define an absent `gaps` (a pointer type if 0 must differ from absent).

### There are no phases, exit conditions or verification commands - Severity: Major
- Affected scope: §8, titled "Changes, phases and tests"
- Finding: The section says only "One pull request". It gives no order of work, no buildable checkpoints and no command with an expected result. The dependencies are real: schema and store come before recording, recording before `afterRun`, and the store before the page. The page, the copy handler and the documentation rows have only "By hand" checks with no pass condition.
- Recommendation: Split the work into ordered phases, for example the pure split, storage, `afterRun` with the contract and notice, the page, then backtest and records. Give each its files, test cases, command and expected result. List what the manual check must show.

### The source of the known-gaps list is not defined - Severity: Major
- Affected scope: §3 "The list of known gaps"
- Finding: The list holds proposals of "the card's product", but `readContext` receives no product id (`dashboard/prflow.go:909`), and `repoKind` returns only the kind and a flag. Its callers are `fetchContextKey` and `reviewnow.go:480`. An implementer must choose between a new parameter and the first product that owns the repository, which can differ from the card's product. The packet file's exact heading and data warning are also not written.
- Recommendation: Specify the new signature and each caller's change, or state the first-owner rule. Give the literal text of the part.

### The register text for D-149 is not stated - Severity: Major
- Affected scope: §8, the `pustaka/docs/` row
- Finding: `brd.html` is listed as changed, but no business rule is named, added or amended. BR-61 says a reviewer asks for changes on "a medium or worse finding", which is no longer true for an uncovered one. BR-79 is the last rule in section 9.6, so a new rule needs a number. The decisions D-149 amends are not listed either.
- Recommendation: State the rule text and its number, the amendment to BR-61, and the decisions amended (at least D-102, D-136 and D-148).

### "The catalog the reviewer was given" is not always what `known` holds - Severity: Nit
- Affected scope: Terms; §4 (`PolicyIDs`)
- Finding: `renderCodingPolicyPart` may leave out policies at the size cap and list at most 40 of their ids (`dashboard/codingpolicy.go:525-543`). `known` is built from all active policies, so the two definitions differ in that case.
- Recommendation: Say that `known` is every active policy of the fetched catalog, including any the cap left out.

**Solid sections**
- D-149, TC-1302 and schema file 32 are the next free values, and the arithmetic on 1,292, 1,101 and 1,126 is correct.
- The transition table, the four-step recording order and the rejected alternatives are clear.
- The `prreview.go` line references I checked are accurate.

Counts: B=1 M=11 N=1
