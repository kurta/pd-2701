# Stage 8: Intermediate Zoom Out Review

* **Target:** `docs/designs/pagerduty_address_book.md` (whole file, lines 1–1563).
  It has not been edited since Stage 5, because the review is running
  uninterrupted.
* **Date:** 2026-12-28
* **Reviewer:** `egm-zoom-out` (standard: zoom-out-standard), starting with no
  knowledge of the project.
* **Inputs:**
  * earlier reports: `zoom_out_report.md`, `comprehension_report.md`,
    `critic_report.md`;
  * the context files.

**Verdict: needs revision. No Blockers.**

The architecture is still sound:

- all requests go through one transport layer;
- exit codes are decided in one place;
- data flows one way: main → pd → output.

Stages 6 and 7 propose about 60 fixes. About a third of them would add code or
text to a design that Stage 5 already judged too big for one hour. Three scope
decisions (C1–C3) would remove about 20 later findings by deleting features
instead of patching them.

---

## Part 1: Decide these first, because each one removes a group of findings

### C1. Major: settle the team flags before applying any team fix

- **Where:** lines 67–93, 172–174, 269–281, 505–511, 741–754, 1121–1135,
  1253–1262, 1556.
- **Conflict:**
  - Stage 5 A2 says cut teams.
  - Stage 5 B3 and Stage 7 A-M3, A-M5, A-N5, A-N7 and B-N12 add team
    hardening instead: case-insensitive matching, a check for an empty name,
    probing PD's search, a fake that models search, a message for 402, and
    wording about cost.
  - Applying both makes no sense.
- **Missed by all stages:** file 11 pages through team-name results "with the
  same `more`, offset and cap rules as users". That means either a second
  paging loop or a shared paging helper, and nobody counted that code.
- **Recommendation:**
  - Keep `--team-id` with its single 404 check. It shows a verified PD trap:
    an unknown team returns 200 with an empty list.
  - Drop `--team-name`. That removes `ErrTeamAmbiguous`, Alternative J, the
    open question about `/teams` search, the Ops/DevOps limitation, Stage 5
    B3, most of A-M5, A-N7, B-N12, half of smoke step 4, and the team-name
    parts of A-M3.

### C2. Major: drop `--api-key`

- **Where:** lines 108–117, 381–386, 732–739, 819–820, 1004, 1490–1493.
- **Why:** removing it goes back to the brief's decision (brief §8, line 202).
  `PAGERDUTY_API_TOKEN=… pdab` already covers one-off runs.
- **It removes:**
  - the rules for which source wins, and the test for them;
  - Alternative I;
  - four copies of the exposure text;
  - every "message names the wrong key source" finding.
- **Keep:** trimming whitespace from the environment variable.

### C3. Major: delete the EPIPE special case rather than adding SIGPIPE handling

- **Where:** lines 121, 542–544, 923–925, 1006, 1483.
- **The finding is real.** Without SIGPIPE handling, a real Go binary writing
  to a broken STDOUT pipe is killed with exit code 141. The in-process EPIPE
  test proves nothing about the real binary.
- **Simplest fix:** delete the EPIPE branch and its test, and document exit
  141 as standard Unix behavior, the same as `yes | head`. The rule at line
  121 then has no exception.
- **Acceptable alternative:** one line, `signal.Ignore(syscall.SIGPIPE)`, if
  exit 0 is wanted. That also needs a manual smoke step, because no unit test
  can prove it.

---

## Part 2: Proposed fixes that are out of proportion or factually wrong

### P1. Major: the request for a Risks & Mitigations section rests on a false premise

- **Raised by:** A-M1 and B-B1.
- **Wrong claim:** that offset drift, the 10,000 cap, unverified `query`
  behavior, wide characters, CSV formula injection and the per-ID cost
  "never appear in the document". All six are at lines 1497–1504, and most
  also appear at 46, 163 and 855–860. Stage 7 only saw lines 1–865.
- **Too severe:** B-B1 is not a Blocker for this exercise.
- **Fix:**
  - Move the existing limitations into one short table: Risk | Accepted or
    mitigated | Where.
  - Delete the scattered copies, so the document gets shorter.
  - Don't score likelihood or impact.

### P2. Major: running out of retries in `detail` needs only a one-line fix

- **Raised by:** A-M2 and Stage 5 B2.
- **The problem is real:** 50 IDs × a 2-minute deadline ≈ 100 minutes.
- **Fix:** put `ErrRetriesExhausted` in the same "stop the run, exit 3" group
  as `ErrAuth` and `ErrForbidden`.
- **Reject:** a circuit breaker, a "K failures in a row" rule, and a retry
  budget shared across the run.
- **Conflict:** A-M2's message `incomplete: printed N of M users` adds another
  message variant. Reuse the existing template.
- **Missed by all stages:** line 466 says exit 3 means "STDOUT may hold a
  partial `list`". `detail` can already leave partial output after a 401 or
  403. Change the wording to "partial output".

### P3. Major: `.` and `..` in IDs: use one structural check instead of special cases

- **Raised by:** A-M3.
- **Missed hazard:** if a rewritten path returns the list response, the
  decoded body has no `user` key. Decoding still succeeds with a nil map, so
  `detail` prints an empty user and exits 0.
- **Fix:** add one rule: "a missing or non-object `user` key is `ErrDecode`".
  It covers `.`, `..`, proxy rewrites and other unknowns. The `.`/`..` check
  then becomes optional.
- **Under C1:** reuse `validateID` for `--team-id`.

### P4. Major: the output-injection finding misreads the design

- **Raised by:** A-M6.
- **Wrong claim:** "`detail` doesn't clean values" is false. Lines 1434–1436
  already replace tab, CR and LF in both output modes. The Technical Plan
  leaves this out, which is another case of the drift found in Stage 5 A3.
- **Conflict:** "document that embedded newlines are kept in CSV"
  contradicts the same design rule.
- **Fix:**
  - Widen the existing replacement from tab/CR/LF to any `unicode.IsControl`
    character. That also covers ANSI escape sequences.
  - Reject `--csv-safe`. CSV formula injection is already an accepted
    limitation.

### P5. Nit: the longer scrub list for recorded fixtures is moot

- **Raised by:** A-N1.
- **Why moot:** the fixtures are written by hand (NFRs; file 20).
- **Fix:** delete lines 620–622, which say they are recorded, and the stale
  path on line 622.

### P6. Nit: don't classify DNS and TLS errors

- **Raised by:** A-N4.
- **Why not:** that code would save at most about 15 s of back-off on a
  misconfigured machine.
- **Fix:** add one sentence explaining why HTTP 500 isn't retried.

### P7. Nit: a 402 from `/teams` needs no new code

- **Raised by:** A-N5.
- **Why:** the existing `ErrUnexpectedStatus` branch already prints PD's
  message and exits 3.

### P8. Nit: SIGTERM

- **Fix:** document "130 = interrupted (SIGINT or SIGTERM)". Don't track
  which signal arrived.

### P9. Nit: comparing against PD's `total` (Stage 5 B1)

- **Why reject it:**
  - it adds an extra request and a new exit outcome;
  - it reports false failures after admin edits;
  - it still misses the case where one user is added and another removed.
- **Fix:**
  - Reword line 121 to "exit 0 means every page was fetched without error".
  - Keep offset drift as a documented limitation.
  - The live test's check against `total` can stay.

### P10. Nit: dynamic column widths and waiting ahead of a 429

- **B4 (widths from the first page):** reject. It reopens the fixed-width
  decision.
- **B5 (wait before a certain 429):** it is already listed as a Future
  Improvement. Leave it there.

### P11. Nit: the cut lists conflict

- **The lists:**
  - Stage 5 A1 cuts teams, `--stats`, `DecodeCell`, golden files and the
    coverage gate.
  - A-M8 cuts `--team-name`, `--stats`, `--file` and aligned `detail` output.
  - B-N1 adds `--ids-only`.
- **Fix:**
  - Publish one tier list, with Tier 3 being the union of the two cut lists.
  - Reject `--ids-only`. The README's `cut -d, -f1 | tail -n +2` pipeline
    already covers it.

---

## Part 3: Fixes that are in proportion (keep as proposed)

- **Test hooks (Stage 6 F3 and Stage 5 A7).** `run` takes a client factory
  or a base `pd.Config` instead of reading the `baseURL` package variable.
  That one parameter removes the global variable and gives CLI tests a fake
  sleep.
- **Back-off constants (Stage 5 A8 and A-N8).**
  - Make the limits constants and drop the 30 s cap, which is never reached
    with waits of 1, 2, 4 and 8 s.
  - State that the fake `Sleep` moves the fake `Now` forward.
- **One template per message** (Stage 5 A3, Stage 6 F2, and B-M2, B-M3 and
  C-M4 in Stage 7). Print waits in whole seconds.
- **Smaller fixes:**
  - **Stage 6 F4:** smoke step 4 expects the wrong exit code.
  - **Stage 6 F5:** name `op` as the 1Password CLI.
  - **C-M2:** reword exit 1.
  - **C-M5:** number the 429 fallback order, and note that `Retry-After`
    isn't in PD's docs.
  - **C-M7:** say that PD's SCIM docs list only `displayName`.
  - **A-N3:** write the `detail` CSV header just before the first successful
    user.
  - **Stage 6 F6 and B-N10:** `ErrDecode` in `detail` is a per-ID failure.
- **Stage 5 A3/A4 matters most: give each rule one home.** Several Stage 7
  findings exist only because the Technical Plan and the Implementation Plan
  have drifted apart.

---

## Part 4: Missed by every stage

- **M1. Nit: `--file` and `--id-list` use different parsers.**
  - **Problem:** `--file` only trims each line. A line holding `PA PB`, or a
    pasted table row, becomes one ID with spaces in it. `validateID` doesn't
    reject spaces, although the brief's §7 did, so the user gets a confusing
    404 instead of a usage error.
  - **Fix:** run the whole file through `splitIDList`, and drop `#` comment
    lines.
- **M2. Nit: the fake PD doesn't need to implement `query` matching.** The only
  `query` test checks that the parameter is passed through unchanged
  (line 1246). Remove the substring matching. This settles the `/users` half
  of A-M5 by deleting code.
- **M3. Nit: "four endpoints" becomes three under C1.** Fix the wording in
  Alternative L.

## Suggested order for applying changes

1. Decide C1–C3.
2. Publish one tier list (P11).
3. Remove the duplication between the Technical Plan and the Implementation
   Plan.
4. Apply Part 3, plus the one-line versions of P2–P4.
5. Fold the limitations into one Risks table (P1).
6. Reject or defer the rest of Part 2.
