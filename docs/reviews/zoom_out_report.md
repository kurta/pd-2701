# Stage 5: Initial Zoom Out Review

* **Target:** `docs/designs/pagerduty_address_book.md` (full file, lines 1–1563)
* **Date:** 2026-12-28
* **Reviewers:** `egm-zoom-out` (standard: zoom-out-standard) and
  `egm-inventive-catalyst` (Mode: REVIEW), run in parallel with fresh context
* **Context:** `docs/pagerduty-api-notes.md`, `concepts_brief.md`, and saved
  copies of five PD docs pages in `review_context/`

---

## Part A: Zoom Out (scope and simplicity)

**Verdict: needs revision, no Blockers.**

The architecture fits the problem:

- One transport layer handles every request.
- Typed errors are mapped to exit codes in one place.
- Output formatting is kept separate from fetching.
- The reuse choices are reasonable and have documented reasons: the standard
  library, `encoding/csv`, and not using go-pagerduty.

The main problem is how much the design asks for in one hour. Several smaller
problems come from the same rules being written out twice.

**Context sufficiency:** passes. The goal and the reason for it are clear.

### A1. Major: too much for one hour, and the staging plan was dropped

- **Where:** Goals (63–148), Detailed Implementation Plan (866–1531),
  Verification Plan (1533–1559). Compare `concepts_brief.md` lines 404–412.
- **What the plan asks for:** about 29 files, including:
  - a separate `pdtest` package;
  - golden files with an `-update` flag;
  - a stats module with median rules;
  - an encode/decode cell grammar;
  - two writer interfaces, each with two implementations;
  - an 85% coverage gate;
  - two live tests.
- **Why this matters:** line 13 says working features are taken for
  granted, so an unfinished tool fails the basic bar.
- **What was lost:** the brief's Tier 1/2/3 cut list was dropped, so nothing
  says what to give up first.
- **Fix:** restore the tiers.
  - **Tier 1:** transport, the retry table, `list` paging, `detail`, table
    output, and offline transport tests.
  - **Cut first:** teams, `--stats`, `DecodeCell`, golden files, and the
    coverage gate.

### A2. Major: team filtering is a feature nobody asked for

- **Where:** lines 21, 67–93, 269–281 (CUJ 7), 505–511, 741–754
  (Alternative J), 1121–1135, 1253–1262, 172–174.
- **The spec asks for three things:** list users, show details, and tests.
- **Teams add:**
  - a second resource;
  - two flags that can't be used together;
  - a check that the team exists;
  - a paged name search;
  - two error types;
  - a special STDERR printout;
  - a matching rule with a known limitation.
- **Weak foundation:** the design says its own behavior depends entirely on
  unverified `/teams?query` behavior.
- **Fix:** remove teams. Or keep only `--team-id` with the 404 check, and
  drop `--team-name`, `ErrTeamAmbiguous` and Alternative J.

### A3. Major: the design is written twice, and the two versions already disagree

The Technical Plan (292–632) and the Detailed Implementation Plan (866–1531)
both state in full:

- the retry table;
- the paging loop;
- the list row format;
- the order of fields in `detail`;
- how the fake server behaves.

The two versions already disagree:

- **Where fixtures come from:** "recorded from the live account" (620–622)
  vs. written by hand (825–826, 1297–1300).
- **Fixture folder:** `internal/pd/testdata/` (622) vs.
  `internal/pd/pdtest/testdata/` (1293).
- **Wait message:** CUJ 4 (241) shows `rate limited (429); waiting 20s,
  attempt 2/5`, but the transport (429) shows `pdab: <status reason>; waiting
  21s (attempt 2/5) GET /users`. Also, a 20 s reset plus jitter never
  prints "20s".
- **Incomplete message:** CUJ 5 (254) shows `incomplete: printed 20 users
  before <error>`, but 499–500 and 912 show `pdab: incomplete: printed N users
  before: <error>`.
- **Where the fake server lives:** file 13 describes the full fake server,
  then says it lives in file 14.

**Fix:** the Technical Plan owns behavior and interfaces. The Implementation
Plan lists each file's responsibilities and points back to it. The CUJs quote
the one official message format.

### A4. Major: the Technical Plan goes down to code level

- **Technical Plan:**
  - pseudocode for the `list` loop (481–494);
  - a `select` snippet (402–403);
  - standard-library helpers listed as plan items (361–375).
- **Implementation Plan:**
  - struct definitions down to each field;
  - helper names (`fit`, `splitIDList`, `dedupe`, `validateID`);
  - details of how the median is computed and how times are rounded
    (933–963, 1017–1033, 1137–1151, 1356–1358).

This is the main cause of A3 and of the length: 1,563 lines for a one-hour
tool.

**Fix:** state the paging loop as a short list of rules (most of that list is
already at 133–138 and 496–498), and leave helper names to the code.

### A5. Nit: `--stats` is a nice-to-have that costs a whole module

- **Where:** 143–145, 589–607, 781–791, 1137–1151, 1264–1272.
- **Origin:** it was added only to replace a speculative benchmark idea.
- **Fix:** cut it first, or reduce it to one line (requests, retries, total
  back-off).

### A6. Nit: `DecodeCell` exists only to test `EncodeCell`

- **Where:** 1321–1323, 1334–1341.
- **Fix:** test `EncodeCell` against fixed expected strings instead.

### A7. Nit: one test hook goes against the "no global state" goal

- **Where:** 1010–1011, against 898–901 and 1034–1035.
- **Problem:** the base URL is injected through a package variable
  (`baseURL`) that tests change, even though `run` is meant to take every
  input as an argument. A shared variable also prevents running CLI tests
  in parallel.
- **Fix:** pass the base URL, or a function that builds the `pd.Config`, as
  an argument to `run`.

### A8. Nit: two time hooks must be kept in step, and three settings are never changed

- **Where:** 1021–1025, 1212–1213.
- **Two time hooks:** `Sleep` and `Now` are injected separately. The deadline
  test only works if the fake `Sleep` moves the fake clock forward, and the
  design never says so.
- **Unused settings:** `MaxAttempts`, `Deadline` and `BackoffCap` can be
  configured, but nothing sets them.
- **Fix:** use one fake clock, or say that the fake `Sleep` advances `Now`.
  Make the three limits constants.

### A9. Nit: some defenses guard against things already shown not to happen

- **Defenses:**
  - The warning for reference stubs, although the probe confirmed that full
    records come back (193–195, 558–561).
  - Removing calendar URL fields at any depth, although `calendar_urls` is
    never requested (555–557, 1400–1401).
  - `GetUser` rejecting an empty ID, which `flags.go` already rejects
    (1118–1119).
  - The `Retry-After` fallback, which PD doesn't document (411).
  - `#` comment lines in `--file` (366).
- **Verdict:** keeping the first two can be defended on privacy and trust
  grounds. The others can be cut first.

### A10. Nit: the CUJ 6 message can blame the wrong source

- **Where:** 266–267.
- **Problem:** "check PAGERDUTY_API_TOKEN" is misleading when the key came
  from `--api-key`.
- **Fix:** name the source the key actually came from.

### Checks that pass

- **Root problem:** the design handles the real causes. Rate limits, offset
  drift, the 10,000 cap, partial failure, and the gap between the spec and
  PD's data are each addressed.
- **Data flow:** the fewest parts possible, one direction only
  (main → pd → output), and exit codes decided in one place.
- **Streaming:** the cost is stated (exit 3 plus a STDERR line).
- **One request at a time:** this matches PD's "Make requests serially".
- **Reuse:** there is no existing code to reuse, and the choice of libraries
  is explained.
- **Dead ends:** none. Future improvements fit the existing hooks.

---

## Part B: Inventive Catalyst (false compromises)

**Verdict: false compromises found.**

Routing every request through one transport layer resolves the conflict
between thorough error handling and a one-hour build. These two constraints
are fixed by PD, not real contradictions, so they weren't raised: PD's
"Make requests serially" rule, and the 10,000-record cap.

### B1. Major: users skipped during paging break "exit 0 means complete"

- **Where:** Goals, "Defined failure behavior". The `list` streaming
  section. Known limitations, "offset drift".
- **Compromise:** if the account changes during paging, a user can be
  skipped. Removing duplicates only fixes users seen twice, not skipped
  ones. So the tool can exit 0 with a user missing, and nobody is told.
- **Resolution:** a reconciliation check.
  - Request `total=true` on the first page, or make one extra
    `limit=1&total=true` call with the same filters.
  - Compare PD's total with the number printed.
  - If they differ, print `pdab: warning: PD reports N users, printed M;
    the account changed during the run` and exit non-zero.
  - The live test already makes this check, so this moves it into the tool.
- **Costs:**
  - One extra request, or a slower first page.
  - A change that adds one user and removes another still slips through.
  - A new exit outcome has to be documented.
  - A run right after an admin edit can be reported as a failure.

### B2. Major: in `detail`, running out of retries is handled per ID

- **Where:** "Per-ID errors in `detail`" and the retry limits.
- **Compromise:** when retries run out on 429s or network errors, the cause
  usually affects the whole run: the quota is used up, or the network is
  down. Yet every later ID still makes up to 5 attempts over 2 minutes. With
  N IDs left, the run can hang for N × 2 minutes. The design already stops
  the whole run on 401 and 403 because "every later ID would fail the same
  way", but it doesn't apply the same reasoning here.
- **Resolution:** a circuit breaker. After the first time retries run out,
  later IDs fail at once ("skipped: circuit open after <cause>"), or the run
  stops with exit 3. Or share one retry budget across the whole run, rather
  than 2 minutes per request.
- **Costs:**
  - A short burst of 503s can drop IDs that would have succeeded a minute
    later.
  - New state with its own tests.
  - One more exit-code rule.

### B3. Major: the chosen team-name rule has the flaws it was chosen to avoid

- **Where:** `--team-name`, Alternative J, and the Known limitation about
  "Ops" and "DevOps".
- **Compromise:** Alternative J rejects "exact match wins, otherwise a single
  partial match" because it silently accepts a lone partial match and its
  result changes when a new team is created. The chosen rule (use the team
  if PD returns exactly one result) does both of those things too:
  `--team-name op` silently picks "DevOps" if it is the only result, and the
  result changes once "Ops" is created. On top of that, it can't pick "Ops"
  while "DevOps" exists.
- **Resolution:**
  - When several teams come back and exactly one name equals the input,
    ignoring case (`strings.EqualFold`), use that team.
  - When the chosen team's name doesn't exactly match the input, print
    `pdab: using team PXXXXXX "DevOps"` on STDERR.
- **Costs:**
  - About 5 lines of matching code, so "the tool does no matching of its own"
    is no longer true.
  - Case-folding rules for non-ASCII names have to be documented.
  - STDERR is sometimes non-empty on success.
  - About three more tests.

### B4. Nit: fixed column widths cut values that would fit

- **Where:** List row format (aligned mode) and Alternative E.
- **Compromise:** fixed widths cut long login emails, and a real value
  ending in `>` looks truncated. But with the default page size of 100, the
  first page often holds every user: the test account has 49.
- **Resolution:**
  - Set column widths from the first page, up to a maximum, and keep them for
    the rest of the run.
  - Only later pages can then be cut.
  - Streaming and the header-after-first-page rule don't change.
- **Costs:**
  - Column widths change with the data and with `--page-size`.
  - The `>` ambiguity shrinks but doesn't go away.

### B5. Nit: waiting for a 429 that is certain to come

- **Where:** rate-limit handling, and Future Improvements.
- **Compromise:** a successful response with `ratelimit-remaining: 0` means
  the next request will get a 429. That request uses up one of only 5
  attempts.
- **Resolution:** after a 2xx response with `ratelimit-remaining: 0`, wait
  `ratelimit-reset` seconds (clamped) before the next request. This is about
  5 lines.
- **Costs:**
  - Sometimes the wait turns out to be unneeded.
  - A test for rate-limit headers on 200 responses.
  - `--stats` has to tell these waits apart from retry waits.

### B6. Nit: exit 0 on a broken pipe only holds in tests

- **Where:** "Broken pipe", in the list format and in `main.go`.
- **Compromise:** in a real Go binary, writing to a broken STDOUT pipe raises
  SIGPIPE and kills the process (exit 141) before the `EPIPE` check can run.
  The design only registers `os.Interrupt` and `SIGTERM`. The documented exit
  0 for `pdab list | head` is therefore only true in tests.
- **Resolution:** either ignore SIGPIPE in `main` (`signal.Ignore`) so that
  exit 0 is real, or document 141 as the usual Unix behavior. Either way, add
  a manual smoke step:
  `./pdab list | head -1; echo ${PIPESTATUS[0]}`.
- **Costs:** ignoring SIGPIPE means every STDOUT write must be checked, which
  the design already requires. Keeping the default leaves an exit code that
  isn't in the exit-code table.

### Considered and not raised

- Sending requests one at a time (Alternative O).
- The 10,000 cap.
- Re-listing everyone instead of fetching by ID (Alternative N).
- Streaming versus buffering (Alternative E). Only the column-width part is
  raised, in B4.
