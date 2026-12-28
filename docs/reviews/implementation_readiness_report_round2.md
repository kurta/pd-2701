# Stage 9: Implementation Readiness Test (round 2)

* **Target:** `docs/designs/pagerduty_address_book.md`, the Detailed
  Implementation Plan (lines 1061–1878), after the D1–D4 revision.
* **Date:** 2026-12-28
* **Mode:** a single stage re-run. The three reviewers each made one pass, in
  parallel, starting with no prior context.
* **Reviewers:**
  * `egm-implementation-readiness` (IR), standard
    implementation-readiness-standard
  * `egm-codebase-details` (CD), standard implementation-readiness-standard
  * `egm-style` (ST), persona only
* **Context:** `docs/pagerduty-api-notes.md`, `concepts_brief.md`, and the
  five saved PD pages in `review_context/`.
* **Round 1 report:** `implementation_readiness_report_round1.md`.

| Reviewer | Verdict | Blocker | Major | Nit |
| :-- | :-- | :-- | :-- | :-- |
| egm-implementation-readiness | NOT READY | 2 | 9 | 16 |
| egm-codebase-details | NOT READY | 1 | 10 | 10 |
| egm-style | REVISE | 1 | 17 | 24 |

## Summary

**Verdict: NOT READY, but the remaining gaps are smaller than in round 1.**

None of the findings ask to reverse a design decision. Each one is a place
where the plan's wording or API sketch leaves the engineer to choose an
answer, or where a test expectation disagrees with the rule it tests.

**Round 1 items now resolved:**

* CLI tests can inject sleep, jitter and clock through `runEnv.Hooks`.
* SIGPIPE is accepted as exit 141.
* The calendar fields target top-level `http_cal_url` and `web_cal_url`.
* Fixtures are hand-written, and the fake server has one exported API.
* The retry values are constants.
* ID validation is one regular expression.

**Facts the reviewers checked and found accurate:**

* **PD API (CD):**
  * `ratelimit-reset` semantics;
  * `Retry-After` being undocumented;
  * the 10,000 offset cap returning HTTP 400;
  * the get-user `include[]` list;
  * the calendar fields being top-level, and returned unasked for the key's
    owner;
  * error codes 2100, 6001 and 2020.
* **Go (CD):**
  * `rand.N(maxJitter)` works with `time.Duration`;
  * `UseNumber` applies to values inside a struct's map field;
  * RE2 `$` doesn't match before a trailing newline;
  * SIGPIPE ends the process when it isn't passed to `Notify`;
  * the `go:embed` pattern is valid;
  * the `pdtest` package avoids an import cycle;
  * `live_test.go` has to be in package `pd_test`.

**Checked by the main session:** the deadline arithmetic in 🔴3 and the
wait-line rounding in 🔴2 are both confirmed. The revision introduced both
errors.

---

## 🔴 Blockers

**🔴1. The `list` header can't be printed as specified.** (IR-B1, ST-B1)
- **Where:** lines 1139–1144 and 1379–1380, Technical Plan 657–662.
- **Problem:** `runList` is told to write the header "once the first page has
  arrived", but its only signal is `onPage`, which "is not called when that
  leaves none".
  - With zero users, the header never prints, which contradicts "the header
    still prints".
  - An empty first page with `more=true` could produce either "list
    incomplete: printed 0 users" or "list failed".
- **Fix:** Add an `onFirstPage func() error` parameter to `ListUsers`. It is
  called once after the first successful response, before any `onPage`, even
  when the page is empty, and `runList` writes the header there. State which
  message an empty first page with `more=true` gives. Add CLI tests for zero
  users and for an empty first page with `more=true`.

**🔴2. The wait-line `<N>` rounding contradicts CUJs 4, 5 and 9.** (IR-B2)
- **Where:** Technical Plan line 599, CUJ lines 262, 275 and 331; plan lines
  1243 and 1319.
- **Problem:** `<N>` is "rounded up to whole seconds", and every wait
  includes jitter.
  - CUJ 4 expects `waiting 20s`, but `ratelimit-reset: 20` plus 100 ms of
    jitter prints `21s`.
  - CUJ 5's 1/2/4/8 s become 2/3/5/9 s, and its "in 15s" and CUJ 9's
    "1m4s" don't follow from any stated rule.
  - Tests compare these lines exactly.
- **Fix (author's choice):** either print the base wait before jitter, or
  round the full wait to the nearest second. Then give the literal expected
  lines for the CUJ 4, 5 and 9 tests with 100 ms of jitter.

**🔴3. The deadline test expectation is wrong.** (CD-B1, IR-M1, ST-M1)
- **Where:** lines 1492–1494, against the rule at 1320–1323.
- **Problem:** with `ratelimit-reset: 60` and 100 ms of jitter, attempt 2
  ends at 60.1 s. The next wait would end at 120.2 s, past the 2-minute
  deadline. So the request fails after attempt 2 with one wait, not after
  attempt 3.
- **Fix:** use `ratelimit-reset: 50`. The waits are 50.1 s and 50.1 s, the
  third would end at 150.3 s, and the request fails after attempt 3 with two
  waits. Or change the expectation to `Attempts=2` with one 60.1 s wait.

---

## 🟡 Majors

**🟡4. Test packages and helpers for `internal/pd` are undefined.** (IR-M2,
CD-M2, CD-M10)
- `newTestClient` returns `*pd.Client`, which implies package `pd_test`.
  But the transport tests call the unexported `get` and check unexported
  constants.
- The wait-line tests also need the log writer, which the helper doesn't
  return.
- **Fix:** files 13, 15, 16, 17 and 18 are `package pd`.
  `newTestClient(t, srv) (*Client, *pdtest.Clock, *bytes.Buffer)`.

**🟡5. The CLI tests have no fake clock they can use.** (CD-M3, ST-M7)
- `fakeTime` lives in a `_test.go` file in `internal/pd`, which other
  packages can't see.
- **Fix:** move it to `pdtest` as `Clock` with `Sleep`, `Now` and `Waits`.
  Use it from both packages.

**🟡6. Phase 1 doesn't build.** (CD-M1, ST-M6)
- Files 7 and 8 use the `Stats` type, which is defined in file 12 (Phase 2).
- **Fix:** move file 12, and file 18 with it, into Phase 1.

**🟡7. Help, flag errors and `usageError`.** (IR-M4, CD-M7, CD-M8, ST-N2,
ST-N3)
- `flag.ErrHelp` has no route to exit 0, so it would map to 3.
- Errors from `fs.Parse` (an unknown flag, `--page-size abc`) aren't wrapped,
  so they would also exit 3.
- `usageError("…%q", kind, id)` is called like a printf function but
  declared as a type, so it won't compile.
- **Fix:**
  - `type usageError struct{ msg string }`, plus a constructor
    `usagef(format, args...)`; `exitCode` uses `errors.As`.
  - Every `fs.Parse` error is wrapped with `usagef`.
  - `run` checks `flag.ErrHelp` first, prints the subcommand usage to STDOUT
    and returns 0.
  - Add a test for an unknown flag (exit 2).

**🟡8. `--file PATH` breaks the "only `main.go` touches `os.*`" rule.**
(IR-M6, CD-M9, ST-M2, CD-N6)
- Nothing opens the file, and open errors and scanner errors (including
  lines over 64 KiB) have no message.
- **Fix:**
  - Add `Open func(string) (io.ReadCloser, error)` to `runEnv`; `main`
    passes `os.Open`.
  - Add a usage message: `cannot read --file "<path>": <err>`, exit 2.
  - Map `scanner.Err()` to the same message.

**🟡9. Ctrl-C output isn't specified.** (IR-M5, ST-M3)
- Nothing prints `pdab: interrupted`.
- `runList` would print "list incomplete" on a cancelled context.
- The order of the error line and the stats lines is not given.
- **Fix:** on `context.Canceled`, `runList` and `runDetail` print nothing.
  `run` prints `pdab: interrupted`, then the stats lines, then returns 130.
  General order: error line first, then stats.

**🟡10. The live test can't get `total`.** (IR-M7, CD-M4, ST-M16)
- `pd_test` can't call `get`, and `ListUsers` doesn't expose `total`.
- **Fix:** split the file:
  - `live_internal_test.go` (package `pd`) holds the paging test and calls
    `get` with `total=true`;
  - `live_test.go` (package `pd_test`) holds the `FlattenUser` check.
  - Both carry the `live` build tag.

**🟡11. The fake can't script "503 on page 3".** (IR-M3)
- `Script` matches only on path prefix. All pages share `/users`, and there
  is no way to let a request through to normal behavior.
- **Fix:** add a `Pass` response (normal behavior for that slot) and a
  `Repeat(r)` marker with a stated signature. CUJ 5 is then
  `Script("/users", Pass, Pass, Repeat(503))`.

**🟡12. The request log can't support the header test.** (CD-M5)
- **Fix:** add a `Header http.Header` field to `pdtest.Request`, cloned while
  holding the mutex.

**🟡13. Fixture loading is unspecified.** (CD-M6, ST-M11, IR-N9)
- The accessors' return types aren't given.
- If the JSON is decoded without `UseNumber`, the 18-digit test loses digits
  before the fake re-encodes it.
- Two more things aren't said: whether reference stubs are built from the
  full records or served from `user_refs.json`, and how the key's owner is
  "marked".
- **Fix:**
  - Accessors return `[]map[string]any` or `map[string]any`, decoded with
    `UseNumber`.
  - The fake strips the calendar fields from every fixture unless the
    include is sent, except for a fixture with `"_owner": true`; that key
    is removed before serving.
  - Choose one source of reference stubs.
  - Say how `list_test` converts fixtures to `[]pd.User`.

**🟡14. Some message templates still aren't exact.** (ST-M8, ST-M9, IR-M9,
IR-N4, IR-N5)
- `<last>` is written as `rate limited (HTTP 429, …)`, and the wait line uses
  `rate limited (429)`, a different form.
- `ErrUnexpectedStatus` doesn't say what happens with no PD code, or where
  the snippet goes.
- `ErrDecode`'s `<detail>` is undefined.
- `<t>` isn't defined as either the sum of the waits or the elapsed time.
- `network error: <err>` would include the raw `*url.Error`, which contains
  the full URL with its query string.
- These usage messages have no text: both ID sources or neither, an empty
  `--team-id`, a bad `--page-size`, and a bad `--format`.
- **Fix:** write out each template in full, with two literal examples
  where it branches. Strip the URL from network errors.

**🟡15. `ErrDecode` for a missing `user` object can't carry the request ID.**
(IR-M9)
- `get` returns only `error`, so `GetUser` can't build the error with
  response metadata after a successful decode.
- **Fix:** `get` calls an optional `validate() error` method on `out` after
  decoding, and wraps any failure as `ErrDecode`.

**🟡16. The invalid-ID guard in `GetUser` and `GetTeam` has no type.**
(ST-M10)
- An untyped error would map to exit 3.
- **Fix:** add an `ErrInvalidID` sentinel, mapped to exit 2, and add it to
  both message tables.

**🟡17. The CUJ 9 test's scripted response isn't pinned.** (IR-M8, ST-N12,
CD-N8)
- **Fix:** state the response (for example 429 with `ratelimit-reset: 16`
  and a PD 2020 body), the input count of 10 IDs, and the exact wait lines
  and failure line it produces.

**🟡18. The transport steps are out of order.** (ST-M4, ST-M5, CD-N1)
- Step 5 retries network errors before step 6 rules out our own
  cancellation.
- Line 1313 can be read as skipping `Retry-After` when `ratelimit-reset` is
  not a number.
- **Fix:** move the cancellation check before classification. Spell out the
  order: `ratelimit-reset`, then `Retry-After`, then back-off. Add a test:
  `ratelimit-reset: abc` with `Retry-After: 7` gives a 7.1 s wait.

**🟡19. `FlattenUser` grouping and sort keys are underspecified.** (ST-M12,
ST-M13, IR-N6, IR-N7)
- How a `*_reference` contact type is grouped isn't stated.
- The order of fields within one contact method isn't stated.
- Byte order puts `teams[10]` before `teams[2]`.
- What `warnings` holds (field names or full messages) isn't stated.
- **Fix:**
  - A reference type is grouped as its base type.
  - The sort key is group rank, then numeric index, then sub-path in byte
    order, with indexes compared as numbers everywhere.
  - `warnings` holds field names.

**🟡20. Table-mode header lines aren't specified.** (ST-M14, IR-N8)
- **Fix:** say whether `list` and `detail` in table mode print a header
  line, and whether trailing padding is trimmed. Otherwise the golden files
  will simply record whatever the code does.

**🟡21. `runDetail` steps are incomplete.** (ST-M15, CD-N7, IR-N1, IR-N2,
ST-N13)
- **Fix:**
  - Add a step 0, `w.Begin()`, and a final step, `w.Flush()`.
  - `<why>` is `gave up` for retries exhausted or circuit open, and
    `was rejected` for 401/403.
  - The "detail stopped" line is left out when no IDs remain.
  - Declare `errDetailPartial` in `main.go`.

**🟡22. Tier boundaries are unclear.** (ST-M17, IR-N12)
- What `detail --format table` prints in Tier 1 isn't stated, since aligned
  output is Tier 2.
- Cutting `--file` breaks the README pipe example and a test.
- The "exact-string checks" that would replace the golden files aren't
  listed.
- **Fix:** say Tier 1 table output for `detail` is unaligned
  `user_id  field  value` rows. List what is removed with each Tier 3 cut.

---

## 🟢 Nits (merged)

* `signal.NotifyContext`'s `stop` is never called, so add `defer stop()`.
  SIGTERM exits 130 rather than the usual 143: map it, or document it. (CD-N5)
* Close `resp.Body` on every attempt. (CD-N2)
* The fake's `Delay` should also end when the request's context is done.
  Otherwise `httptest.Server.Close` waits out the full delay. (CD-N3)
* A Go 1.22+ `ServeMux` pattern `/users/{id}` doesn't match `/users/`.
  Register the empty-ID route explicitly, or parse paths by hand. (CD-N4)
* Add `(*Server).Close()` for the connection-refused test. (IR-N10)
* Give the decoded page shape: `Users []User`, `More bool`. (CD-N10)
* Make the 10 MiB body limit an `ErrDecode`. (ST-N8)
* Sentinel representation: `var ErrAuth = &APIError{Kind: Auth}`. Say
  whether `*TeamNotFoundError` unwraps to its `*APIError`. (IR-N3, ST-N6)
* List the fields set on the open-circuit error instead of `…`. (ST-N5)
* Give the order of checks: flag parse, then sources and format, then IDs,
  then the API key. (IR-N15)
* The usage text is free-form and not compared in tests. Say so. (IR-N16)
* The live-test command is `./internal/pd` in one place and `./...` in
  another. Pick one. (IR-N13, ST-N15)
* Name the three `include[]` values in file 10. (ST-N16)
* Say how the live test picks "the first user". (ST-N17)
* Live paging at page size 7 with 49 users ends exactly on `total`. Whether
  PD returns `more=false` there is unprobed. (CD-N9)
* The back-off total's zero form is `0s`, not `0.0s`. (IR-N14)
* `--stats` smoke step: write `requests=10`, and define `Requests`.
  (ST-N11)
* `fit` at exactly the width prints the value unchanged. (ST-N24)
* Each tab, CR or LF becomes one space, in labels as well as values.
  (ST-N10)
* Markdown and wording:
  * the CSV header code span breaks across a line;
  * the `json:"country_code"` sentence;
  * two code spans side by side with no verb between them;
  * "most-graded";
  * "still be writing";
  * the long file headings and "24a";
  * the bare `errDetailPartial` table cell;
  * the subjective golden-file sentence.

  (ST-N1, N4, N7, N18, N20–N23)
* File 28 is partly stale: the calendar note was already corrected. Say
  how "Unverified" markers are replaced. (ST-N19)
* The `-h` wording says the parsers "exit", but they return. (ST-N3)
* The empty-ID-list rule says "after filtering". Use the Technical Plan's
  wording instead. (ST-N14)

---

## Recommended next step

All 22 items are fixes to specification text. 🔴2 is the only one that needs
an author decision: whether the wait line prints the base wait or the
rounded full wait. Applying the rest is mechanical.
