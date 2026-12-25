# Hide secrets in a pull request's text before a review reads it

- **Status:** In Review
- **Target:** v0.138.0, D-183, amends BR-32 and L-4 for one packet part
- **Asked by:** the operator, 2026-12-25

## Problem

A reviewer card's packet carries the pull request's title, description and diff as one part,
`.gaos/packet/context/pull-request.md` (`dashboard/prreview.go:545-556`). The egress pass (`Screen`,
`dashboard/egress.go`) refuses the whole dispatch when a detector matches it. Two things are wrong.

1. **It blocks a review for a value nobody added.** A diff shows unchanged lines around a change. When one of
   them holds a password, the pull request cannot be reviewed at all, and its author can do nothing about it.
2. **It misses the value somebody did add.** `env-assignment` is anchored to the start of a line and allows only
   blanks before the name (`dashboard/egress.go`, the detector table). An added line of a diff starts with `+` and
   a removed one with `-`, so `+  password: hunter2hunter2` is sent. Confirmed with a probe on 2026-12-25.

Measured on 60 real pull requests (35,533 diff lines): the assignment shape, allowing a diff marker, matches 2
lines, both unchanged lines of YAML files. Hiding values therefore costs almost no readable code.

## Decision

GAOS replaces every value that looks like a secret with `***` in the title, the description and the diff, before the
packet is built. The egress pass is unchanged and still runs on the result: what the hiding misses and a detector
finds still refuses the dispatch.

### What is hidden

`maskSecrets(text string) (string, int)`, in a new `dashboard/secretmask.go`, answers the text and how many values
it hid. It works line by line, never adds or removes a line, and keeps a line's first character when it is a diff
marker, so that every line number and hunk header stays true. In this order:

1. **A private key.** From a line that `private-key-block` matches to the line with `-----END`, every line's text
   becomes `***`. The end of a file in the diff (a line `--- <name> (<status>)`, `github.go` `renderDiffN`), a hunk
   header (`@@`) or the end of the text also ends it, so a key that is cut off hides no other file. One value.
2. **The known token shapes.** Every other detector of the table except `env-assignment`: each match becomes `***`.
   Of `basic-auth-url` the scheme stays: `https://***@host`.
3. **An assignment at the start of a line.** An optional diff marker, blanks, an optional `- ` or `export `, a name
   (letters, digits, `_`, `.`, `-`, optionally quoted) that holds one of the detector's words, then `:` or `=`: when at least six non-blank characters follow,
   everything after the separator becomes `***`. The words are those of `env-assignment`, with `-` also accepted in
   `api-key`, `private-key` and `access-key`. A whole value `${NAME}` stays (`envReference`, v0.137.2).
4. **An assignment inside a line.** A name with one of those words followed by `:`, `=`, `:=` or `=>` and a quoted
   value of six or more characters without blanks: the text between the quotes becomes `***`. The same name followed directly by `=` and six or
   more characters other than blanks, quotes and `&;,(){}$<`: those become `***`.

Rule 3 covers everything `env-assignment` matches, so a part that went through it no longer trips that detector.

### What the reviewer is told

When at least one value was hidden, the part starts, after its heading, with one line: "GAOS hid N value(s) that look
like a password or a key as `***`. The real text is not `***`: never report it as broken code. A hidden value on an
added line is a secret committed to the repository: report it when a policy covers it." It is GAOS's own text, above
the pull request's.

### Where

| File | Change |
|---|---|
| `dashboard/secretmask.go` | new: `maskSecrets` |
| `dashboard/prreview.go` | `prPacketParts` masks title, description and diff, and adds the line |
| `dashboard/secretmask_test.go` | new: TC-1539 (what is hidden and what stays), TC-1540 (a card's packet passes `Screen` and holds no value; the egress pass still refuses what the hiding misses) |
| `pustaka/docs/` | BR-32 and L-4 amended, D-183, the register, the changelog, `integrations/pr-agents.html` |

The stored prompt (BR-41) is the packet, so it holds `***` and not the value.

## Alternatives

- **Add the diff marker to the detector and go on refusing.** Closes gap 2 and makes problem 1 worse: every pull
  request that touches a file with a password in it is unreviewable.
- **Hide in every packet part.** Other parts are written by GAOS or by an operator; a secret there is a mistake to
  stop, not to work around. L-4 stays a refusal for them.
- **Hide only what a detector matched.** Leaves gap 2.

## Risks

- **A secret in a shape no rule knows is sent.** True today as well. Known: a value on the line after its name
  (`password: |`), a value of fewer than six characters, and a name without one of the words.
- **A reviewer misses a defect in a hidden value.** Accepted; the measurement says it is rare, and the line above
  tells the reviewer that something was hidden.
- **Nobody is stopped by the block any more.** A person used to see the blocked card. Now the reviewer reports a
  secret on an added line when a policy covers it, and GAOS logs how many values it hid, never which.

## Non-goals

The unit-test builder's, the fixer's and the triager's parts; the screens on what GAOS posts (`screenBody`); removing
a secret from a repository.
