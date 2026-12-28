# Stage 7: Critic Review

* **Target:** `docs/designs/pagerduty_address_book.md`, FeatureRange (lines
  1–865)
* **Date:** 2026-12-28
* **Mode:** uninterrupted. Each reviewer ran once, in parallel, starting with
  no knowledge of the project.
* **Reviewers:**
  * `egm-design` (standard: feature-spec-standard)
  * `egm-structural` (standard: feature-spec-standard)
  * `egm-style` (persona only)
* **Context:**
  * `docs/pagerduty-api-notes.md`
  * `concepts_brief.md`
  * five saved PagerDuty docs pages in `review_context/`

| Reviewer | Verdict | Blocker | Major | Nit |
| :-- | :-- | :-- | :-- | :-- |
| egm-design | Revise | 0 | 8 | 10 |
| egm-structural | Changes requested | 1 | 6 | 12 |
| egm-style | No Blockers | 0 | 7 | 14 |

---

## Part A: Design critic (`egm-design`)

**Verdict: Revise.** The design is strong on alternatives, CUJs and the retry
table. The Majors are:

- a missing risks section;
- three gaps in how errors are handled;
- a Go runtime behavior that breaks the broken-pipe plan;
- a test fake built on search behavior nobody has checked;
- output injection;
- the one-hour scope.

### A-M1. Major: risks are not collected in one place

- **Where:** across lines 37–52, 118–138, the Alternatives, and 816–835.
- **Problem:** several limitations never appear in the document at all:
  - offset drift skipping users;
  - the 10,000-record cap;
  - unverified `query` behavior;
  - misaligned wide characters;
  - CSV formula injection;
  - the cost of one request per ID.
- **Fix:** add a Risks & Mitigations section. Give each risk its likelihood
  and impact, its mitigation or "accepted", and where it is documented.

### A-M2. Major: `detail` keeps going after retries run out

- **Where:** lines 469–477 and 422–427.
- **Problem:**
  - If 50 IDs are given during an outage, each one waits out its own
    2-minute deadline. The run lasts about 100 minutes and keeps adding load
    to a rate-limited key.
  - The design already stops the whole run on 401 and 403 because every
    later ID would fail the same way. The same reasoning applies here.
- **Fix:** treat running out of retries, and network-class failures, as fatal
  (exit 3, "incomplete: printed N of M users"). Or stop after K IDs in a row
  run out of retries. Also say where `ErrDecode` belongs.

### A-M3. Major: ID checks miss `.` and `..`, and team flags aren't checked

- **Where:** lines 102–107, 369–375, 75–89 and 505–511.
- **Problems:**
  - `url.PathEscape` leaves `.` and `..` as they are. A server or proxy may
    rewrite those paths to `/users/`, which is verified to return the whole
    user list. Whether PD does this is unverified, but it is cheap to rule
    out.
  - `--team-id ""` would request `/teams/`, which skips the check that the
    team exists.
  - `--team-name ""` sends `query=`, which may "resolve" to the only team on
    a single-team account.
- **Fix:**
  - Check user and team IDs with the same validator.
  - Reject an empty or blank `--team-name`.
  - Fail if a single-item response has no `user` or `team` object, or
    contains a `users` or `teams` list.

### A-M4. Major: broken-pipe handling doesn't match how Go behaves

- **Where:** lines 542–544.
- **Problem:** by default, a Go program killed by a broken pipe exits with
  SIGPIPE (code 141). The `EPIPE` branch therefore never runs, `--stats`
  never prints, and `pdab list | head` fails under `pipefail`.
- **Fix:**
  - Call `signal.Ignore(syscall.SIGPIPE)` and add a test for it.
  - State that exit 0 after `EPIPE` is a deliberate exception to the rule at
    line 121.

### A-M5. Major: the fake PD builds in `query` behavior nobody has verified

- **Where:** lines 170–181, 82–93, CUJ 7, and 613–614.
- **Problem:** the fake hard-codes case-insensitive substring matching, and
  CUJ 7 and the "Ops"/"DevOps" accepted cost both depend on it. If PD
  actually matches on prefixes, the offline tests still pass while the live
  tool behaves differently.
- **Fix:**
  - Probe both endpoints first; the account has only 2 teams.
  - Make the fake match what PD actually does, or keep it simple and say
    the tests don't model PD's search.
  - Rewrite CUJ 7's third case.

### A-M6. Major: text from PD can inject into the output (security)

- **Where:** lines 521–525, 562–587 and 859–860.
- **Problem:** a user can set their own name, job title, description and
  labels.
  - **Terminal escapes:** ESC/ANSI codes pass through to the terminal.
  - **Forged `detail` rows:** `detail` doesn't clean values, so a newline in
    a description can create fake `user_id field value` lines that `grep`
    or `awk` would accept as real.
  - **CSV formulas:** formula injection is deferred with no rationale.
- **Fix:**
  - Use one sanitiser that replaces all control characters (`unicode.IsControl`).
  - Document that embedded newlines are kept as-is in CSV.
  - Either add `--csv-safe`, or record formula injection as an accepted risk.

### A-M7. Major: `--api-key` reverses a brief decision without a real trade-off

- **Where:** lines 108–117, 381–386, Alternative I and 819–820. Compare
  `concepts_brief.md` line 202.
- **Problem:**
  - Rejecting "env only" amounts to restating the decision.
  - `PAGERDUTY_API_TOKEN=… pdab …` already covers one-off runs.
- **Fix:**
  - Drop the flag, or name a use case the environment variable can't serve
    and accept the exposure.
  - Say whether the environment variable is trimmed.
  - Make the 401 message name the key's real source.

### A-M8. Major: one hour is not enough for this scope, and there is no staging plan

- **Where:** Overview, and Goals (63–148).
- **Problem:**
  - The brief's Tier 1/2/3 plan (brief lines 404–412) was dropped.
  - "About 80 lines" for the transport is an unsupported estimate.
- **Fix:**
  - Restore the staging plan. Cut first: `--team-name`, `--stats`,
    `--file`, and aligned `detail` output.
  - Drop or justify the line count.

### Nits (design)

- **A-N1. Fixtures contradict each other.** Lines 620–622 vs. 825–826. If
  the fixtures are recorded, the scrub list must also cover:
  - IDs;
  - `html_url` and `self`, which contain the account subdomain;
  - `avatar_url`, `job_title` and `description`;
  - contact labels;
  - nested notification-rule contact methods.
- **A-N2. Message formats differ between the CUJs and the plan.** The
  document also doesn't say how a wait with jitter added is rounded when
  printed.
- **A-N3. When the `detail` CSV header is written is undefined.** Write it
  just before the first successful user.
- **A-N4. Some errors are retried wrongly.** A 500 isn't retried, but
  permanent errors such as DNS "no such host" and TLS/x509 failures are.
  Explain why 500 is left out, and don't retry permanent network errors.
- **A-N5. `/teams` can return 402.** The account plan may lack the Teams
  feature. Map that to a clear message.
- **A-N6. SIGTERM exits 130.** Track which signal arrived, or document that
  130 covers both.
- **A-N7. Team errors and the usage text.** Say that a team-resolution
  failure prints only its own message, not the full usage text.
- **A-N8. The 30 s back-off cap is never reached.** With 5 attempts the waits
  are 1, 2, 4 and 8 s.
- **A-N9. Users skipped during paging aren't mentioned to users.** The
  limitation needs to be in the help text and the README.
- **A-N10. The live test can fail on its own.** It fails if the account
  changes between the `total` call and the paging run. Note this.

**Verified against the context, no finding:**

- 960 requests per minute, and requests one at a time.
- A 429 can arrive with no headers or body.
- `ratelimit-reset` is the wait to use.
- The 10,000-record cap and HTTP 400 past it.
- How `more` works.
- The live probe results.
- The include behavior.

---

## Part B: Structural (`egm-structural`)

**Verdict: changes requested.** The required sections are all present except
Risks & Mitigations.

### B-B1. Blocker: no Risks & Mitigations section

- **Problem:** the standard's "Risks & Limits" clause isn't met. These risks
  are scattered or left to the README:
  - the team-name ambiguity;
  - offset drift skipping users;
  - the 10,000 cap;
  - `--api-key` exposure;
  - CSV formula injection (listed only as a Future Improvement);
  - wide characters;
  - unverified `/teams` `query` behavior.
- **Fix:** add `## Risks & Mitigations` after Alternatives Considered, as a
  table with the columns Risk | Category | Impact | Mitigation or accepted
  limit.

### Majors (structural)

- **B-M1. Heading levels.** "Additional Resources" and "Future Improvements"
  are H3s under the NFRs section. Make them H2s, or put them under an
  Appendix. The horizontal rules are used in only one part of the document.
- **B-M2. Wait message.** CUJ 4 (line 241) and the transport section (line
  429) give different formats. Define it once.
- **B-M3. Incomplete message.** CUJ 5, the `list` section and Alternative E
  give three different forms.
- **B-M4. Fixture source.** Lines 620–622 and 825–826 disagree.
- **B-M5. The exit-code rules contradict each other:**
  - **EPIPE:** exiting 0 on a broken pipe breaks the rule at line 121.
  - **Exit 1:** it is defined as "some printed", but also covers "every ID
    failed".
  - **Exit 2:** "nothing was fetched" doesn't fit `ErrTeamAmbiguous`.
- **B-M6. Alternative I.** Its reason for rejection restates the decision
  instead of giving a trade-off, and it overturns the brief's §8 without
  saying so.

### Nits (structural)

- **B-N1. Missing alternatives from the brief.** `list --ids-only`, reading
  only the first field from `--file`, and dropping `--file` are absent.
  Piping a table row into `--file -` becomes one escaped ID and returns a
  404.
- **B-N2. Decisions are filed as test results.** Settled facts sit under Open
  Questions, and the `detail` format is a decision, not a test result.
- **B-N3. Order of the `query` questions.** Put `/users` first, and name the
  endpoint in each heading.
- **B-N4. The retry table breaks a bullet list.**
- **B-N5. Retry order is unclear.** In the 429 cell, the order of
  `ratelimit-reset`, `Retry-After` and back-off is ambiguous. `Retry-After`
  isn't documented by PD.
- **B-N6. SIGTERM's exit code is unstated.**
- **B-N7. Diagram typo.** A `|` in the diagram runs into the box border.
- **B-N8. Formatting.** Line 21 is too long, and there is a double blank line
  at line 346.
- **B-N9. CUJ 6 mixes a rule with an outcome.** The 401 message also doesn't
  name the key's source.
- **B-N10. `ErrDecode` in `detail` isn't classified.** It also isn't said
  which layer turns a 404 into `ErrTeamNotFound`.
- **B-N11. Missing links.** There are no links to the List teams and Get team
  pages.
- **B-N12. Team-filter cost is understated.** `--team-name` can take more
  than one request.

---

## Part C: Style (`egm-style`)

**Verdict: no Blockers.** The writing is mostly dry and direct, with no
hyperbole.

### Majors (style)

- **C-M1. Fixture source contradicts itself** (lines 620–622 vs. 825–826).
- **C-M2. Exit 1 has two definitions** (line 464 vs. 476–477). Reword it as
  "`detail` completed, and one or more IDs failed (possibly all)".
- **C-M3. "STDOUT is complete" has an unstated exception.** Add the EPIPE
  exception to line 121.
- **C-M4. Message strings disagree:**
  - the wait, incomplete and 401 messages;
  - the per-ID message format isn't defined (CUJ 3 has no `pdab:` prefix).

  Give one template per message, and make the CUJs quote it.
- **C-M5. The 429 fallback order reads as a contradiction.** Use a numbered
  order: `ratelimit-reset`, then `Retry-After`, then back-off. Note that
  `Retry-After` isn't documented by PD, and update line 129 to match.
- **C-M6. "Resolved by live tests" includes decisions.** The `detail` format
  and the `_reference` warning aren't test results. Rename the heading or
  split the list.
- **C-M7. The SCIM claim goes beyond the evidence.** Lines 50–51 and 640–641
  state it as fact, but the notes say live SCIM was never checked.

### Nits (style)

- **C-N8. "Sane range" is vague.** Line 129: say "1–60 s".
- **C-N9. "Clear message" is subjective.** Line 136: quote the message.
- **C-N10. Informal phrases.** "for real", "fail on cue", "not the hard
  part", "at all" (lines 141, 37–38, 46).
- **C-N11. Drop "as decided".** Line 604.
- **C-N12. Unbacked line counts.** "About 80 lines" (391, 778) isn't backed by
  anything, and the brief said about 50.
- **C-N13. "About a second" is unmeasured.** Line 626.
- **C-N14. "No separate 400 case" overstates.** It was checked with only two
  inputs.
- **C-N15. "Commands never see a 429" is too strong.** Say "never handle a
  429 directly".
- **C-N16. The `/users` `query` question doesn't name its endpoint.**
- **C-N17. Calendar removal is ambiguous.** Say: "Delete any key named
  `calendar_urls`, `http_cal_url` or `web_cal_url` at any depth".
- **C-N18. The `list extra` hint is wrong.** "IDs go in --id-list" makes no
  sense for `list`.
- **C-N19. `--help` is missing.** It is left out of the help paragraph at line
  387.
- **C-N20. Imprecise wording:**
  - The exit 2 definition is too narrow.
  - Calling the library's internals "hidden from the reader" is inaccurate:
    the library is open source.
  - It is "three endpoints", but the tool uses four.
  - Claims need numbers: "won't see", "small fraction".
- **C-N21. Repeated content.** API-key exposure is described in four places,
  the team-name cost in two, and the `encoding/csv` choice in three.

---

## Cross-reviewer overlap (for consolidation)

| Issue | Raised by |
| :-- | :-- |
| No Risks & Mitigations section | A-M1, B-B1 |
| Conflicting fixture source | A-N1, B-M4, C-M1 (also Stage 5 A3, Stage 6 F1) |
| Message formats differ | A-N2, B-M2, B-M3, C-M4 (also Stage 5 A3, Stage 6 F2) |
| Exit-code contract (EPIPE, exit 1, exit 2) | B-M5, C-M2, C-M3 |
| SIGPIPE defeats the EPIPE handling | A-M4 (also Stage 5 B6) |
| `--api-key` rationale; 401 message names the wrong source | A-M7, B-M6, B-N9 (also Stage 5 A10) |
| No retries left → run-wide failure | A-M2 (also Stage 5 B2) |
| Scope versus one hour; staging plan dropped | A-M8 (also Stage 5 A1) |
| `ErrDecode` in `detail` unclassified | A-M2, B-N10 (also Stage 6 F6) |
| 429 fallback order and `Retry-After` | B-N5, C-M5 |
| Decisions filed as test results | B-N2, C-M6 |
| SIGTERM → 130 | A-N6, B-N6 (also Stage 6 F9) |
