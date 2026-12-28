# Consolidated Review Report: PagerDuty address-book CLI

* **Target:** `docs/designs/pagerduty_address_book.md` (Status: Proposed,
  1,563 lines)
* **Date:** 2026-12-28
* **Mode:** consolidated. Stages 5 → 6 → 7 → 8 → 9 ran in order without
  checkpoints. The document was not edited between stages.
* **Split:**
  * FeatureRange: lines 1–865
  * DetailedRange: lines 866–1563
* **Context given to reviewers:**
  * `docs/pagerduty-api-notes.md`
  * `concepts_brief.md`
  * saved copies of five PD docs pages in `review_context/`: rate limits,
    pagination, list users, get user, list teams
* **Stage reports:**
  * [`zoom_out_report.md`](./zoom_out_report.md)
  * [`comprehension_report.md`](./comprehension_report.md)
  * [`critic_report.md`](./critic_report.md)
  * [`intermediate_zoom_out_report.md`](./intermediate_zoom_out_report.md)
  * [`implementation_readiness_report.md`](./implementation_readiness_report.md)
* **Failed reviewers:** none. All 12 reviewer runs completed.

## Bottom line

**The architecture holds up. The document is not ready to implement.**

**What every stage agreed on:**

- one transport layer for all PD calls;
- exit codes decided in one place;
- data flowing one way, main → pd → output;
- the standard library, with no dependencies;
- requests sent one at a time.

**What blocks implementation:**

1. **The command-line tests have no way to replace the sleep.** The
   rate-limit, retry and Ctrl-C tests either sleep for real or can't be
   written.
2. **The broken-pipe design doesn't match how Go behaves.** A real binary is
   killed with SIGPIPE (exit 141) before the `EPIPE` → exit 0 branch can run.

**The most common Major problem:** the same rules are written twice, once in
the Technical Plan and again in the Implementation Plan, and the two copies
now disagree. That disagreement shows up in:

- the message formats;
- where fixtures come from and where they live;
- the fake server's API;
- the sanitising rules.

**Main scope concern (Stages 5 and 8):** too much for one hour, with no
staging plan. Stage 8 found that about a third of the fixes proposed in
Stages 6 and 7 would add more code, and recommends making three scope
decisions first, before any edits. Each decision removes a group of
findings.

| Severity | Count |
| :-- | :-- |
| ⚖️ Author decisions (do first) | 4 |
| 🔴 Blocker | 2 |
| 🟡 Major | 17 |
| 🟢 Nit | 5 groups |
| ⛔ Rejected or deferred by Stage 8 | 8 |

---

## ⚖️ Author decisions (each removes a group of findings)

Each decision has more than one defensible answer, so it is the author's call.
Both sides are given.

### D1. `--team-name`: keep or drop

- **Option 1: drop `--team-name`, keep `--team-id`** (Stage 8's
  recommendation).
  - The `--team-id` 404 pre-check stays. It demonstrates a verified PD
    behavior: an unknown team ID returns 200 with no users.
  - Removed with `--team-name`: `ErrTeamAmbiguous`, Alternative J, the open
    question about how `/teams` matches names, the Ops/DevOps limitation,
    and a second paging loop.
- **Option 2: keep `--team-name`.** Then also:
  - prefer an exact case-insensitive match, and print a STDERR note when a
    partial match is used (Stage 5 B3);
  - test what PD's `/teams?query` actually matches (A-M5);
  - reject an empty name (A-M3);
  - correct the cost wording, which ignores the extra paged lookup (B-N12).
- **Raised by:** S5-A2, S5-B3, S7-A-M3, S7-A-M5, S7-A-N5, S7-A-N7,
  S7-B-N12, S8-C1, S9-CB-M7 (partly).

### D2. `--api-key`: keep or drop

- **Option 1: drop it** (Stage 8's recommendation, and what the brief first
  decided). `PAGERDUTY_API_TOKEN=… pdab` already covers one-off runs.
  - Removed: the precedence rules, Alternative I, four copies of the
    exposure text, and every "message names the wrong key source" finding.
- **Option 2: keep it.** Then:
  - give a concrete use case the environment variable can't serve
    (A-M7, B-M6);
  - make the 401 message name the source actually used;
  - define what `--api-key ""` does (CB-N13).
- **Raised by:** S5-A10, S7-A-M7, S7-B-M6, S7-B-N9, S7-C-N21, S8-C2,
  S9-CB-N13.

### D3. Broken pipe: ignore SIGPIPE, or accept exit 141

This decision resolves Blocker 🔴2 below.

- **Option 1: call `signal.Ignore(syscall.SIGPIPE)` in `main()`.** Writes
  then return `EPIPE`, and the documented exit 0 becomes real. It needs a
  smoke test that writes enough output to really break the pipe.
- **Option 2: delete the `EPIPE` branch, and document exit 141 as normal
  Unix behavior** (Stage 8's recommendation). This is less code. The "exit 0
  means STDOUT is complete" rule then has no exception.
- **Raised by:** S5-B6, S7-A-M4, S7-B-M5(a), S7-C-M3, S8-C3, S9-CB-B1,
  S9-IR-M4.

### D4. One staging plan, with tiers and phases

- **The brief's Tier 1/2/3 cut list was dropped.** The reviewers' cut lists
  now conflict with each other.
- **Proposed:**
  - Tier 1 is the transport, the retry table, `list` paging, `detail` by ID,
    table output and offline transport tests.
  - Tier 3 (cut first) combines both cut lists: teams (whatever is left
    after D1), `--stats`, `--file`, aligned `detail`, `DecodeCell`, golden
    files and the coverage gate.
  - Add IR-M1's five build phases, each ending with
    `go build ./... && go test ./...`.
- **Raised by:** S5-A1, S5-A5, S5-A6, S7-A-M8, S8-P11, S9-IR-M1.

---

## 🔴 Blockers

### 🔴1. Command-line tests can't replace sleep, jitter or the clock

- **Problem:** `baseURL` is the only hook into the command-line code.
  - The CUJ 4 test (wait out a 429) would really sleep 20 s.
  - The CUJ 5 test (retries running out) would sleep 15 s.
  - The Ctrl-C test can't be built.
  - The "under 5 seconds" target fails.
- **Fix:**
  - Add an unexported hook in `cmd/pdab`, either
    `newClient func(pd.Config) *pd.Client` or `testConfig func(*pd.Config)`.
    It replaces the `baseURL` package variable.
  - Say exactly how `run` builds `pd.Config`: `BaseURL`, `APIKey`, and
    `Log: stderr`.
  - Tests that set the hook must not call `t.Parallel()`.
- **Raised by:** S9-IR-B1, S9-CB-M2, S6-F3, S5-A7, S8 Part 3, S9-ST-M3,
  S9-IR-N8.

### 🔴2. SIGPIPE makes "EPIPE → exit 0" impossible as designed

- **Fix:** resolved by decision D3.
- **Under either option:**
  - Replace smoke step 3. With 49 rows the output fits in the pipe buffer,
    so the pipe never breaks.
  - Check the tool's exit status, not `head`'s, using `pipefail` or
    `${PIPESTATUS[0]}`.
- **Raised by:** S9-CB-B1, S9-IR-M4, S5-B6, S7-A-M4, S9-IR-N4.

---

## 🟡 Majors

### Document integrity (fix these first; they cause many of the others)

**🟡3. Give each rule one home.**

- **The Technical Plan owns** behavior and interfaces.
- **The Implementation Plan owns** each file's responsibilities, and points
  back to the Technical Plan for the rules instead of restating them.
- **Cut** pseudocode and helper names, which belong at code level.
- **Bring the architecture diagram's names up to date:** `do` should be
  `get`, and `GetTeam` / `FindTeams` should be `ResolveTeam`. Drop
  "about 80 lines".
- **Raised by:** S5-A3, S5-A4, S8 Part 3, S9-CB-N12, S7-C-N12, S7-C-N21.

**🟡4. One exact template for each user-visible message, and one owner for
each.** Covers:

- the wait line;
- the `incomplete:` line;
- the per-ID failure line (no doubled `GET /users/PBAD`);
- 401 and 403;
- team not found;
- top-level errors;
- the reference-stub warning.

Also:

- Give each error kind its exact `Error()` phrase.
- Print waits in whole seconds (`Round(time.Second)`), with the number of the
  next attempt.
- Print the `incomplete:` line only after the team has been resolved, and
  never for EPIPE or Ctrl-C.
- Make the CUJs quote the templates exactly.

**Raised by:** S5-A3, S6-F2, S7-A-N2, S7-B-M2, S7-B-M3, S7-C-M4, S9-IR-M2,
S9-IR-M6, S9-CB-M9, S9-CB-N11, S9-ST-N15.

**🟡5. Settle the fixtures and the fake server API.**

- **Fixtures:**
  - The fixtures are written by hand, as the NFRs and file 20 say. Delete
    "recorded from the live account" and the stale path at lines 620–622.
  - Keep everything under `internal/pd/pdtest/testdata/`.
- **Fake server API (file 14, exported):** `Server`, `New(t, users, teams)`,
  `URL()`, `Script(prefix, ...Response)` where `Response{Status, Header,
  Body, Delay}`, `Requests()`, and a `SetUsers` or `OnRequest` hook for the
  paging test where data shifts between requests. The request log is
  guarded by a mutex.
- **Fixture accessors:** say what each one returns.
- **File 13:** keeps only `newTestClient`.
- **Raised by:** S5-A3, S6-F1, S7-A-N1, S7-B-M4, S7-C-M1, S8-P5, S9-IR-M8,
  S9-CB-M8, S9-ST-M4, S9-IR-N5.

**🟡6. Collect the risks and limitations into one short table.**

- **Columns:** Risk | Accepted or mitigated | Where.
- **Remove** the copies scattered elsewhere.
- **Rows:**
  - offset drift (users skipped during paging; also goes in the help text)
  - the 10,000 cap
  - undocumented `query` behavior
  - wide characters
  - CSV formula injection (accepted)
  - per-ID cost
  - API-key exposure (if D2 keeps the flag)
- **Not a Blocker:** Stage 8 showed that most of these items are already in
  the README outline. Stage 7 saw only lines 1–865.
- **Raised by:** S7-A-M1, S7-B-B1, S8-P1, S7-A-N9.

### Error handling and exit codes

**🟡7. Decide which errors stop `detail`.**

- **Stop at once and return the error unwrapped:**
  - `ErrAuth`
  - `ErrForbidden`
  - `ErrRetriesExhausted`
  - `ctx.Err() != nil` (exit 130)
  - a STDOUT write error
- **Per-ID failures (report and continue):** `ErrNotFound`, a 4xx
  `ErrUnexpectedStatus`, and `ErrDecode`.
- **Define the partial-failure error:** `errDetailPartial` lives in
  `exitcode.go` and is returned as
  `fmt.Errorf("%d of %d IDs failed: %w", …)`.
- **Add a test:** cancel during the second of three IDs, and expect exit 130
  with no further requests.
- **Raised by:** S5-B2, S6-F6, S7-A-M2, S7-B-N10, S8-P2, S9-IR-M3,
  S9-CB-M3, S9-ST-M6.

**🟡8. Make the exit-code wording match the rules.**

- **Exit 0:** "every page was fetched without error". Add the EPIPE
  exception only if D3 chooses Option 1.
- **Exit 1:** "`detail` completed; one or more IDs failed, possibly all".
- **Exit 2:** "input could not be resolved to one target", which covers an
  ambiguous team.
- **Exit 3:** "STDOUT may hold partial output", for either command.
- **Exit 130:** covers SIGINT or SIGTERM.
- **Where codes are set:** `exitCode` maps the errors that commands return.
  Help, an unknown command and EPIPE are handled earlier, in `run`.
- **Raised by:** S6-F9, S6-F10, S7-B-M5, S7-C-M2, S7-C-N20, S7-A-N6,
  S7-B-N6, S8-P2, S8-P8, S8-P9, S9-ST-M1, S9-CB-N2.

**🟡9. Close the remaining paths to the empty-ID hazard.**

- **Missing `user` key:** a missing or non-object `user` key in a
  single-user response is `ErrDecode`. This one rule covers `.`, `..` and
  any proxy rewriting. Without it, a list body decodes to a nil map and
  `detail` prints an empty user with exit 0.
- **Dot IDs:** also reject `.` and `..`, which is cheap.
- **Team IDs:** apply the same `validateID` and `url.PathEscape` to team
  IDs. Detect an explicitly empty `--team-id` with `fs.Visit` and treat it
  as a usage error.
- **`--file` parsing:** run `--file` input through the same splitter as
  `--id-list`, so `PA PB` on one line becomes two IDs. Drop `#` comment
  lines.
- **Raised by:** S7-A-M3, S8-P3, S8-M1, S9-CB-M6, S9-CB-M7, S9-CB-N9.

**🟡10. Fix the `calendar_urls` handling (checked against
`review_context/pd-get-user.html`).**

- **What PD returns:** `http_cal_url` and `web_cal_url` as top-level
  fields. PD returns them automatically when you view your own profile with
  a user-level token. There is no `calendar_urls` key.
- **Fix:**
  - The main rule becomes "delete keys named `http_cal_url` or
    `web_cal_url` at any depth". `calendar_urls` stays as a backstop.
  - Put the two URLs at the top level of the fixture.
  - Move the live check to `FlattenUser` output.
- **Raised by:** S9-CB-M1, S7-C-N17.

**🟡11. Decode and build URLs in exactly one way, in `transport.go`.**

- **Decoding:** `json.NewDecoder(bytes.NewReader(body))` with
  `dec.UseNumber()`.
- **URLs:** `url.Parse(BaseURL + path)`, then `u.RawQuery = q.Encode()`. Do
  not set `url.URL.Path` or use `JoinPath`, which would escape the path a
  second time or remove `..` segments.
- **Error messages:** record the escaped path.
- **Test:** the fake sees `RawPath == "/users/bad%20id%21"`.
- **Raised by:** S9-IR-M5, S9-CB-M4, S9-CB-M5.

**🟡12. Use one sanitiser for every printed value.** Replace any
`unicode.IsControl` character with a space, in both commands and both
formats. This widens the existing rule, which only covers tab, CR and LF, and
also covers ANSI escape sequences. State the rule in the Technical Plan,
where it is missing.

- **Raised by:** S7-A-M6, S8-P4.

### Fill in behavior left undefined

**🟡13. Define the command-line behavior the plan leaves open.**

- **Empty pages:** `onPage` is called once for every successful page, even an
  empty one, so the header still prints for zero users.
- **Help:** `flag.ErrHelp` and `pdab <cmd> -h` print to STDOUT and exit 0.
- **Usage text:** write out the usage text.
- **Usage errors:** declare `type usageError struct{msg}` with
  `newUsageError(...)`.
- **File errors:** inject an `open` function so `flags.go` doesn't call
  `os` directly. File errors, bad IDs and `bufio.ErrTooLong` are usage
  errors.
- **Input order:** read or split, trim, skip empty entries, validate, then
  remove duplicates.
- **Raised by:** S9-IR-M7, S9-IR-M10, S9-CB-M9, S9-CB-N8.

**🟡14. Specify the `detail` writer.**

- **Constructor:** `NewDetailWriter(format, w)`.
- **Table mode:** `Begin` does nothing. Columns are separated by two spaces,
  and the last column isn't padded.
- **Row order:**
  1. group rank
  2. type
  3. numeric index (so `phone[2]` comes before `phone[10]`)
  4. sub-path, byte order
- **Contact-method groups:**

  | PD type | Group |
  | :-- | :-- |
  | `email_contact_method` | `contact_email` |
  | `phone_contact_method` | `phone` |
  | `sms_contact_method` | `sms` |
  | `push_notification_contact_method` | `push` |

- **Warnings:** `run` prints each warning.
- **CSV header:** written just before the first user that succeeds.
- **Raised by:** S9-IR-M11, S7-A-N3.

**🟡15. Golden files and test plumbing.**

- **`-update` flag:** declare it once, in a new `internal/output/golden_test.go`.
  Add that file to the file list.
- **Time hooks:** state that the fake `Sleep` moves the fake `Now` forward.
- **Constants:** `MaxAttempts`, `Deadline` and `BackoffCap` become
  constants. Drop `BackoffCap`: with waits of 1, 2, 4 and 8 s it is never
  reached.
- **Jitter:** use `rand.N(501*time.Millisecond)`.
- **Tests:** fix the test jitter at 0.
- **Raised by:** S9-IR-M9, S5-A8, S7-A-N8, S9-IR-N6, S9-ST-N5.

### Accuracy and clarity

**🟡16. State only what the evidence supports.**

- **SCIM:** say "PD's SCIM docs list only `displayName`; the live SCIM API
  wasn't checked".
- **"Resolved by live tests":** move the decisions out of that list. The
  `detail` format and the reference warning belong in Goals or Decisions.
- **`Retry-After`:** give the fallback order as a numbered list
  (`ratelimit-reset` → `Retry-After` → back-off). Label `Retry-After` as
  not documented by PD.
- **Fake PD's `query` matching:** delete it. The only test checks that
  `query` is passed through unchanged.
- **Ops/DevOps limitation (if D1 keeps teams):** word it conditionally.
- **Raised by:** S7-C-M5, S7-C-M6, S7-C-M7, S7-B-N2, S7-B-N5, S7-A-M5,
  S8-M2, S9-ST-N3, S9-ST-N12.

**🟡17. Name `op` as the 1Password CLI and say what `op run` does.**

- **What `op run` does:** it puts the secret in the child process's
  environment.
- **Placeholders:** mark the `op://…` values as examples.
- **Raised by:** S6-F5, S9-IR-N9, S9-ST-N13.

**🟡18. Fix smoke step 4.**

- **Split it into two steps:**
  - 4a: a real team, exit 0.
  - 4b: `--team-id PNOTEAM`, exit 2.
- **If D1 drops teams:** remove 4a.
- **Raised by:** S6-F4, S9-IR-N3, S9-CB-N1, S9-ST-M5.

**🟡19. `main` vs `run`.**

- **Candidate printing:** `run`, not `main`, prints the team candidates and
  the warnings.
- **Wording:** narrow "takes every input as an argument" and "the only file
  that touches `os`" to what is true after 🔴1 and 🟡13.
- **Raised by:** S9-ST-M2, S9-CB-N3, S9-ST-M3.

---

## 🟢 Nits (grouped)

**🟢20. Transport details.**

- Close every response body.
- A timeout while reading the body counts as a network error.
- Read up to the size limit plus one byte, and report an oversized body as
  its own error rather than as `ErrDecode`.
- Cut the 200-byte error snippet at a character boundary.
- `Config.Log` defaults to `io.Discard`.
- Add one sentence on why HTTP 500 isn't retried.
- Give the team paging page size, the response envelopes, and the PD error
  envelope.
- Say that the sentinels are `*APIError` values with only `Kind` set, and
  that the team candidates are retrieved with `errors.As`.
- State the order of the `--stats` output and the final error line.

**Raised by:** S9-CB-N4–N7, S7-A-N4, S9-IR-N1, S9-IR-N2, S9-IR-N7.

**🟢21. Live tests.**

- Count only non-empty pages, or assert at least `ceil(total/7)`. PD may
  return `more=true` at an exact boundary.
- Declare the live test as `package pd`.
- Note that the test can fail if the account changes during the run.

**Raised by:** S9-CB-N10, S7-A-N10.

**🟢22. Trim defenses that guard against conditions already shown not to
happen.**

- Drop `DecodeCell`, and test `EncodeCell` against fixed strings.
- Drop `GetUser`'s second empty-ID check.
- Keep the reference-stub warning and the calendar URL removal, for privacy
  and trust reasons.

**Raised by:** S5-A6, S5-A9, S9-ST-N18.

**🟢23. Structure and formatting.**

- **Headings:** make Additional Resources and Future Improvements H2s,
  and use horizontal rules the same way throughout.
- **Open Questions:** list `/users` first and name the endpoint in each.
- **Retry table:** fix where it breaks the bullet list.
- **Diagram:** fix the box that runs into its border.
- **Long line:** rewrap line 21.
- **Blank line:** remove the extra one at line 346.
- **CUJ 6:** take the precedence rule out of the "Given" step.
- **Links:** add the Teams page links.
- **Numbering:** heading "24a" breaks it.
- **Row order:** the Technical Plan leaves out `contact_method.<type>`.
- **Undefined terms:** EGM and Goldfish.
- **Cross-reference:** link the "line numbers" Non-Goal to Alternative C.
- **Unclear test:** reword the 30 s vs. 10 s deadline test.

**Raised by:** S7-B-M1, S7-B-N3, S7-B-N4, S7-B-N7, S7-B-N8, S7-B-N9,
S7-B-N11, S9-ST-N17, S6-F7, S6-F8, S6-F11, S6-F12, S6-F13, S9-ST-N4.

**🟢24. Wording.**

- **Vague or informal phrases:**
  - "sane range" (line 129)
  - "clear message" (136)
  - "for real", "on cue", "not the hard part", "at all"
  - "as decided"
- **Unmeasured claims:**
  - "about a second" (626)
  - "no separate 400 case" (196–198)
- **"Commands never see a 429":** say "never handle a 429 directly".
- **`list extra` hint:** it doesn't apply to `list`.
- **`--help`:** missing from the help paragraph.
- **Library wording:**
  - "hidden from the reader": the library is open source.
  - "three endpoints": the tool uses four.
- **Unquantified claims:** "won't see", "small fraction".
- **Phrasing:**
  - the "exactly one result" sentence;
  - a rationale under the wrong bullet;
  - "our own context";
  - unnamed `include[]` values;
  - the `CountryCode` sentence;
  - "to prove";
  - "clearest proof";
  - "guards against map order";
  - "shouldn't contradict itself";
  - `id` and `fit()`.

**Raised by:** S7-C-N8–N11, S7-C-N13–N16, S7-C-N18–N20, S9-ST-N1, S9-ST-N2,
S9-ST-N6–N11, S9-ST-N14, S9-ST-N16.

---

## ⛔ Rejected or deferred by Stage 8 (no action unless the author disagrees)

| Proposal | Why it was rejected or deferred | Source |
| :-- | :-- | :-- |
| Compare PD's `total` with the number printed, with a new exit outcome | Costs an extra request. Gives false failures after an admin edits users. Still misses a user added while another is removed. Keep it as a documented limitation (🟡6). | S5-B1 → S8-P9 |
| Circuit breaker, or a retry budget shared across the run | 🟡7's one-line rule (stop the run on `ErrRetriesExhausted`) is enough. | S5-B2, S7-A-M2 → S8-P2 |
| Column widths set from the first page | Reopens the fixed-width decision. Widths would change with `--page-size`. | S5-B4 → S8-P10 |
| Waiting ahead of time when `ratelimit-remaining` is 0 | Already listed under Future Improvements. | S5-B5 → S8-P10 |
| A `--csv-safe` flag | Formula injection is already an accepted limitation. | S7-A-M6 → S8-P4 |
| A longer scrub list for recorded fixtures | Doesn't apply: the fixtures are written by hand. | S7-A-N1 → S8-P5 |
| Not retrying DNS or TLS errors | Saves at most about 15 s on a misconfiguration. | S7-A-N4 → S8-P6 |
| A dedicated 402 handler for `/teams` | The existing `ErrUnexpectedStatus` already shows PD's message. | S7-A-N5 → S8-P7 |
| `list --ids-only` | The README's `cut` pipeline already covers it. | S7-B-N1 → S8-P11 |

---

## Traceability matrix

Prefix: `S5` = Stage 5 (A = zoom-out, B = inventive catalyst),
`S6` = Stage 6, `S7` = Stage 7 (A = design, B = structural, C = style),
`S8` = Stage 8, `S9` = Stage 9 (IR = implementation readiness,
CB = codebase details, ST = style).

| Raw finding | Action item |
| :-- | :-- |
| S5-A1 | D4 |
| S5-A2 | D1 |
| S5-A3 | 🟡3, 🟡4, 🟡5 |
| S5-A4 | 🟡3 |
| S5-A5 | D4 |
| S5-A6 | D4, 🟢22 |
| S5-A7 | 🔴1 |
| S5-A8 | 🟡15 |
| S5-A9 | 🟢22 |
| S5-A10 | D2 |
| S5-B1 | ⛔ |
| S5-B2 | 🟡7 |
| S5-B3 | D1 |
| S5-B4, S5-B5 | ⛔ |
| S5-B6 | D3, 🔴2 |
| S6-F1 | 🟡5 |
| S6-F2 | 🟡4 |
| S6-F3 | 🔴1 |
| S6-F4 | 🟡18 |
| S6-F5 | 🟡17 |
| S6-F6 | 🟡7 |
| S6-F7, F8, F11, F12, F13 | 🟢23 |
| S6-F9, F10 | 🟡8 |
| S7-A-M1 | 🟡6 |
| S7-A-M2 | 🟡7 |
| S7-A-M3 | D1, 🟡9 |
| S7-A-M4 | D3, 🔴2 |
| S7-A-M5 | D1, 🟡16 |
| S7-A-M6 | 🟡12 |
| S7-A-M7 | D2 |
| S7-A-M8 | D4 |
| S7-A-N1 | 🟡5, ⛔ |
| S7-A-N2 | 🟡4 |
| S7-A-N3 | 🟡14 |
| S7-A-N4 | 🟢20, ⛔ |
| S7-A-N5 | D1, ⛔ |
| S7-A-N6 | 🟡8 |
| S7-A-N7 | D1 |
| S7-A-N8 | 🟡15 |
| S7-A-N9 | 🟡6 |
| S7-A-N10 | 🟢21 |
| S7-B-B1 | 🟡6 (downgraded per S8-P1) |
| S7-B-M1 | 🟢23 |
| S7-B-M2, B-M3 | 🟡4 |
| S7-B-M4 | 🟡5 |
| S7-B-M5 | 🟡8, D3 |
| S7-B-M6 | D2 |
| S7-B-N1 | ⛔ |
| S7-B-N2 | 🟡16 |
| S7-B-N3, N4, N7, N8, N9, N11 | 🟢23 |
| S7-B-N5 | 🟡16 |
| S7-B-N6 | 🟡8 |
| S7-B-N10 | 🟡7 |
| S7-B-N12 | D1 |
| S7-C-M1 | 🟡5 |
| S7-C-M2, C-M3 | 🟡8 (C-M3 also D3) |
| S7-C-M4 | 🟡4 |
| S7-C-M5, C-M6, C-M7 | 🟡16 |
| S7-C-N8–N11, N13–N16, N18–N20 | 🟢24 (C-N20 also 🟡8) |
| S7-C-N12, C-N21 | 🟡3 (C-N21 also D2) |
| S7-C-N17 | 🟡10 |
| S8-C1 | D1 |
| S8-C2 | D2 |
| S8-C3 | D3 |
| S8-P1 | 🟡6 |
| S8-P2 | 🟡7, 🟡8 |
| S8-P3 | 🟡9 |
| S8-P4 | 🟡12 |
| S8-P5–P10 | ⛔ / 🟡8 |
| S8-P11 | D4 |
| S8-M1 | 🟡9 |
| S8-M2 | 🟡16 |
| S8-M3 | D1 |
| S9-IR-B1 | 🔴1 |
| S9-IR-M1 | D4 |
| S9-IR-M2 | 🟡4 |
| S9-IR-M3 | 🟡7 |
| S9-IR-M4 | 🔴2 |
| S9-IR-M5 | 🟡11 |
| S9-IR-M6 | 🟡4 |
| S9-IR-M7 | 🟡13 |
| S9-IR-M8 | 🟡5 |
| S9-IR-M9 | 🟡15 |
| S9-IR-M10 | 🟡13 |
| S9-IR-M11 | 🟡14 |
| S9-IR-N1, N2, N7 | 🟢20 |
| S9-IR-N3 | 🟡18 |
| S9-IR-N4 | 🔴2 |
| S9-IR-N5 | 🟡5 |
| S9-IR-N6 | 🟡15 |
| S9-IR-N8 | 🔴1 |
| S9-IR-N9 | 🟡17 |
| S9-CB-B1 | 🔴2 |
| S9-CB-M1 | 🟡10 |
| S9-CB-M2 | 🔴1 |
| S9-CB-M3 | 🟡7 |
| S9-CB-M4, M5 | 🟡11 |
| S9-CB-M6 | 🟡9 |
| S9-CB-M7 | 🟡9, D1 |
| S9-CB-M8 | 🟡5 |
| S9-CB-M9 | 🟡4, 🟡13 |
| S9-CB-N1 | 🟡18 |
| S9-CB-N2 | 🟡8 |
| S9-CB-N3 | 🟡19 |
| S9-CB-N4–N7 | 🟢20 |
| S9-CB-N8 | 🟡13 |
| S9-CB-N9 | 🟡9 |
| S9-CB-N10 | 🟢21 |
| S9-CB-N11 | 🟡4 |
| S9-CB-N12 | 🟡3 |
| S9-CB-N13 | D2 |
| S9-ST-M1 | 🟡8 |
| S9-ST-M2, M3 | 🟡19 (M3 also 🔴1) |
| S9-ST-M4 | 🟡5 |
| S9-ST-M5 | 🟡18 |
| S9-ST-M6 | 🟡7 |
| S9-ST-N3, N12 | 🟡16 |
| S9-ST-N5 | 🟡15 |
| S9-ST-N13 | 🟡17 |
| S9-ST-N15 | 🟡4 |
| S9-ST-N17, N4 | 🟢23 |
| S9-ST-N18 | 🟢22 |
| S9-ST-N1, N2, N6–N11, N14, N16 | 🟢24 |

## Suggested order of work

1. **Decide D1–D4.** This removes or simplifies about 20 findings.
2. **Fix the document's structure first** (🟡3, 🟡4, 🟡5), because the drift
   between duplicated rules causes many of the other findings.
3. **Resolve the Blockers** (🔴1, plus 🔴2 through D3).
4. **Apply the error-handling and behavior items** (🟡7–🟡15).
5. **Correct accuracy and clarity** (🟡16–🟡19).
6. **Apply the Nits in one sweep.**
7. **Re-run Stage 9 once on the revised implementation section.**
