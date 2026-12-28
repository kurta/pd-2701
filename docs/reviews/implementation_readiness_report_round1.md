# Stage 9: Implementation Readiness Test

* **Target:** `docs/designs/pagerduty_address_book.md`, the detailed
  implementation section (lines 866–1563)
* **Date:** 2026-12-28
* **Mode:** uninterrupted. The three reviewers each made one pass, in
  parallel, starting with no prior context.
* **Reviewers:**
  * `egm-implementation-readiness` (standard: implementation-readiness-standard)
  * `egm-codebase-details` (standard: implementation-readiness-standard)
  * `egm-style` (persona only)
* **Context:** same as earlier stages.

| Reviewer | Verdict | Blocker | Major | Nit |
| :-- | :-- | :-- | :-- | :-- |
| egm-implementation-readiness | NOT READY | 1 | 11 | 9 |
| egm-codebase-details | NOT READY | 1 | 9 | 13 |
| egm-style | No Blockers | 0 | 6 | 18 |

> **Checked by the main session:** codebase-details M1 below is right. The
> saved `review_context/pd-get-user.html` shows `http_cal_url` and
> `web_cal_url` as top-level user fields. PD returns them automatically when
> you view your own profile with a user-level token, and the docs show no
> `calendar_urls` key in responses. The design's main rule removes the wrong
> key.

---

## Part A: Implementation readiness (`egm-implementation-readiness`)

**Verdict: NOT READY.** The file list, the retry, paging and exit-code rules,
and the test lists are mostly precise. What fails is the wiring between files,
which file owns each message, and how tests replace parts of the system. In
those places the implementer would have to make design decisions.

### IR-B1. Blocker: the command-line tests can't replace the sleep or the jitter

- **Problem:** `baseURL` is the only hook.
  - CUJ 4 would really sleep 20 s.
  - CUJ 5 would sleep 1 + 2 + 4 + 8 s.
  - The Ctrl-C test can't be built at all.

  This breaks the "under 5 seconds" rule.
- **Fix:**
  - Add an unexported `newClient func(pd.Config) *pd.Client`, or a
    `testConfig func(*pd.Config)` hook, that tests override to set `Sleep`,
    `Jitter` and `Now`.
  - Say exactly how `run` builds `pd.Config`: `BaseURL`, `APIKey`, and
    `Log: stderr`.

### Majors

- **IR-M1. No phases or checkpoints.** The plan lists 29 files with no order.
  - **Fix:** add five phases, each ending with
    `go build ./... && go test ./...`:
    1. transport and fake
    2. users, teams and stats
    3. output
    4. cmd
    5. docs and the live test
- **IR-M2. No file owns the STDERR messages, and the specified texts
  contradict the CUJs.**
  - **Hint text:** nothing adds the hint "check PAGERDUTY_API_TOKEN".
  - **Team ID:** "team not found: PTEAMO1" needs the ID wrapped into the
    error.
  - **"incomplete" line:** it would print for errors raised before any rows
    (401, team errors, Ctrl-C, EPIPE).
  - **Doubled per-ID text:** the per-ID line repeats itself:
    `pdab: PBAD: GET /users/PBAD: …`.
  - **Top-level errors:** nothing defines how they are printed.
  - **Phrases per error kind:** missing for every kind except 404.

  **Fix:**
  - Add a table that maps each error class to its exact STDERR line.
  - Give the exact `Error()` phrase for each kind.
  - Wrap with `fmt.Errorf("team not found: %s: %w", …)`.
  - Print the "incomplete" line only after the team has been resolved, and
    never for EPIPE or Ctrl-C.
- **IR-M3. `runDetail` keeps going after Ctrl-C and exits 1 instead of 130.**
  - **Gaps:**
    - EPIPE on STDOUT doesn't stop the loop.
    - `ErrDecode` has no place in the per-ID list.
    - `errDetailPartial` isn't defined.
  - **Fix:**
    - List the conditions that stop the loop: `ErrAuth`, `ErrForbidden`,
      `ctx.Err() != nil`, and STDOUT write errors. Each returns its error
      unwrapped.
    - Define `fmt.Errorf("%d of %d IDs failed: %w", n, m, errDetailPartial)`,
      with the sentinel in `exitcode.go`.
- **IR-M4. In the real binary, a broken pipe is killed by SIGPIPE (exit
  141), not exit 0.** The test's fake writer hides this, and 49 rows fit in
  the pipe buffer.
  - **Fix:**
    - Call `signal.Ignore(syscall.SIGPIPE)` in `main()`.
    - Add a smoke test that writes enough output to really break the pipe.
- **IR-M5. Where JSON is decoded and how URLs are built is scattered and
  left open.**
  - **`UseNumber`:** it is mentioned in `detail.go`, which never decodes
    anything.
  - **Double escaping:** assigning an already-escaped path to `url.URL.Path`
    escapes it again.
  - **Team IDs:** `teams.go` doesn't escape them.
  - **Fix:**
    - `transport.go` decodes with `json.NewDecoder(...)` and calls
      `UseNumber()`.
    - Build the URL as `url.Parse(BaseURL + path)` and set `u.RawQuery =
      q.Encode()`.
    - Escape team IDs in `teams.go`.
- **IR-M6. The wait-line format contradicts itself.** These are undefined:
  - the reason text for each error class;
  - how a wait that includes jitter is rounded for display;
  - whether the attempt number shown is the next one or the one that failed.

  **Fix:** give one format string. The reasons are `rate limited (429)`,
  `server error (503)`, `network error` and `timeout`. Round waits with
  `d.Round(time.Second)`, and show the number of the next attempt.
- **IR-M7. It's unclear whether `onPage` is called for an empty page.** If
  it isn't, an empty account or team never prints the header.
  - **Fix:** call `onPage` exactly once per successful page, even when it is
    empty, and add tests for zero users.
- **IR-M8. The fake PD's API contradicts itself (files 13 and 14).**
  - The `scripted` response type is undefined.
  - The return types of the fixture accessors are undefined.
  - There is no hook for the "shifting data" test.
  - The request log isn't guarded by a mutex.

  **Fix:** give file 14's exported API:
  - `type Server`, `New(t testing.TB, users, teams)`, `URL()`
  - `Script(prefix, ...Response)`, with `type Response
    struct{Status; Header; Body; Delay}`
  - `Requests() []Request`
  - `SetUsers` or `OnRequest`

  File 13 then keeps only `newTestClient`.
- **IR-M9. Two golden-file test files would each register the `-update`
  flag.** That makes the tests panic.
  - **Fix:** declare the flag once, in a named `golden_test.go`, and add it
    to the file list.
- **IR-M10. `flags.go` needs `os.Open`, which breaks the "only `main.go`
  touches `os`" rule.** These are also unspecified:
  - the exit code for a file error;
  - whether a bad ID aborts the whole run or only skips that ID;
  - the order of split, validate and de-duplicate;
  - how `flag.ErrHelp` is handled;
  - the usage text;
  - the `usageError` constructor.

  **Fix:**
  - Inject an `open` function.
  - File errors and bad IDs are `usageError` (exit 2).
  - Fix the order: split or read, trim, skip empty, validate, de-duplicate.
  - Define help behavior and write out the usage text.
  - Declare `type usageError struct{msg}` with `newUsageError(format, …)`.
- **IR-M11. The `detail` writer's API and table layout are incomplete.**
  These are unspecified:
  - the constructor;
  - what `Begin` does in table mode;
  - the column separator and padding;
  - the sort comparator (sorting bytes puts `phone[10]` before `phone[2]`);
  - the mapping from contact-method type to group (`push` comes from
    `push_notification_contact_method`);
  - who prints the warnings.

  **Fix:**
  - Add `NewDetailWriter(format, w)`.
  - Table `Begin` does nothing.
  - Separate columns with two spaces and don't pad the last column.
  - Sort by group rank, then type, then numeric index, then sub-path.
  - Spell out the type-to-group map.
  - `run` prints each warning as `pdab: <id>: <warning>`.

### Nits

- **IR-N1. Team paging is underspecified.** No page size is given for team
  paging, and the response and error envelopes aren't stated.
- **IR-N2. The sentinel errors' type is unstated.** They are `*APIError`
  values with only `Kind` set. Retrieve the candidates with `errors.As`.
- **IR-N3. Smoke step 4 expects a real team to exit 2.** A real team should
  exit 0. Split the step in two.
- **IR-N4. `| head -3` reports `head`'s exit status, not the tool's.** Use
  `pipefail` or `PIPESTATUS`.
- **IR-N5. Fixture source and paths conflict with the Technical Plan.** The
  file 13 and line 611 locations disagree too.
- **IR-N6. The jitter range's endpoints aren't defined.** Use
  `rand.N(501*time.Millisecond)`.
- **IR-N7. The order of `--stats` output and the final error line is
  undefined.**
- **IR-N8. Tests that set `baseURL` must not use `t.Parallel()`.**
- **IR-N9. The `op` placeholders should be marked as examples.**

---

## Part B: Codebase details (`egm-codebase-details`)

**Verdict: NOT READY.**

**Confirmed accurate:**

- the 10,000-record cap (the last allowed request is offset 9900, limit 100)
- `ratelimit-reset` and the 429 body (code 2020)
- `Retry-After` isn't documented by PD
- `team_ids[]`
- `/teams` accepts `query`, `offset`, `limit` and `more`
- these Go features are used correctly: `signal.NotifyContext`,
  `rand.N(Duration)`, built-in `min`, `slices.Sort` on durations,
  `Duration.Round`, `FieldsFunc`, importing `internal/pd/pdtest` from
  `cmd/pdab`, and `//go:embed`

### CB-B1. Blocker: "EPIPE → exit 0" can't work in a real Go binary

- **Problem:** `os/signal` documents that writing to a broken pipe on fd 1
  or 2 kills a program that hasn't called `Notify` for SIGPIPE. So
  `pdab list | head` exits 141.
- **Why tests miss it:** the in-process test passes, and smoke step 3's 5 KB
  fits in the pipe buffer.
- **Fix:**
  - Call `signal.Ignore(syscall.SIGPIPE)` before `run`. The write error then
    arrives as `*fs.PathError` wrapping EPIPE, which `errors.Is` matches.
  - Add a smoke test that pipes enough output, for example with
    `--page-size 1`.

### Majors

- **CB-M1. The `calendar_urls` handling targets a key PD doesn't return
  (confirmed above).**
  - The live test "`calendar_urls` absent" can never fail.
  - The raw map may legitimately contain `http_cal_url` for the token's own
    user.
  - The fixture and the "nested `web_cal_url`" test model the wrong shape.

  **Fix:**
  - Put `http_cal_url` and `web_cal_url` at the top level of the fixture.
  - The main rule becomes "remove them at any depth".
  - Check the live test against `FlattenUser` output.
- **CB-M2. The `cmd/pdab` tests can't replace `Sleep`.** Same as IR-B1.
  - **Fix:** use a `newClient` or `testConfig` hook, with no `t.Parallel()`.
- **CB-M3. `detail` handles Ctrl-C badly.** It exits 1 instead of 130 and
  prints an error line for each remaining ID.
  - **Fix:** stop and return `ctx.Err()`. Add a test that cancels during the
    second of three IDs.
- **CB-M4. Nothing says who calls `UseNumber`, so the "large integer prints
  exactly" requirement can't be met.**
  - **Fix:** `get` decodes with `json.NewDecoder` plus `UseNumber()`.
    Struct targets aren't affected.
- **CB-M5. Building URLs could double-escape or clean the path.**
  - Assigning to `url.URL.Path` turns `bad%20id%21` into
    `bad%2520id%2521`.
  - `url.JoinPath` cleans `..` segments.
  - **Fix:** use `url.Parse(BaseURL + path)` so `RawPath` is kept. Add a
    test that the fake sees `r.URL.RawPath == "/users/bad%20id%21"`.
- **CB-M6. The empty-ID hazard is only half closed.**
  - `.` and `..` survive `PathEscape`, and a proxy may rewrite them to
    `/users/`.
  - `GetUser` given a `{"users":[...]}` body returns a nil map with no
    error, so `detail` prints nothing and exits 0.
  - **Fix:** reject `.` and `..`. A missing or non-object `user` key is
    `ErrDecode`. Add tests.
- **CB-M7. The team ID isn't checked or escaped, and an empty `--team-id` is
  silently ignored.**
  - **Fix:**
    - Apply `validateID` and `PathEscape` to team IDs.
    - Use `fs.Visit` to detect when a flag was given, so that an explicit
      empty value is a usage error.
- **CB-M8. Files 13 and 14 contradict each other, and the fixture paths
  conflict with lines 611–622.** This breaks the Zero-Decision Rule.
- **CB-M9. Behavior the tests check is undefined:**
  - the wait-line format and rounding;
  - `flag.ErrHelp`;
  - whether `onPage` is called for an empty page;
  - when the `incomplete:` line prints.

### Nits

- **CB-N1. Smoke step 4 expects the wrong exit code.**
- **CB-N2. SIGTERM exits 130.** Document it, or use `context.Cause`.
- **CB-N3. `main` can't print the team candidates.** Say `run` does, and
  name the file that holds `errDetailPartial`.
- **CB-N4. `resp.Body.Close()` isn't mentioned.** A timeout while reading
  the body should count as a network error and be retried.
- **CB-N5. The 10 MiB `LimitReader` truncates silently.** Read limit+1 bytes
  and report the overflow.
- **CB-N6. The 200-byte error snippet can split a UTF-8 character.**
- **CB-N7. `Config.Log` has no default.** Use `io.Discard`.
- **CB-N8. A `bufio.Scanner` line over 64 KiB returns `ErrTooLong`.** Map it
  to a usage error.
- **CB-N9. A line holding `PA PB` survives as one ID.** The brief's §7 says
  to reject whitespace inside IDs.
- **CB-N10. The live paging test assumes `more=false` at the exact boundary
  (49 = 7 × 7).**
  - Count non-empty pages, or assert at least `ceil`.
  - The test must be in `package pd`.
- **CB-N11. Per-ID STDERR formats differ** (CUJ 3 vs. the plan).
- **CB-N12. The architecture diagram uses old names:** `do(req)`, `GetTeam`
  and `FindTeams`, and "about 80 lines".
- **CB-N13. `--api-key ""` behavior is undefined.**

---

## Part C: Style (`egm-style`)

**Verdict: no Blockers.** The writing is mostly plain and factual.

### Majors

- **ST-M1. "The only place exit codes are decided" isn't true.** Help, an
  unknown command and EPIPE all set exit codes in `run`.
  - **Fix:** narrow the claim, or route all three through `exitCode`.
- **ST-M2. `main` can't print the team candidates.** The CUJ 7 test calls
  `run`. Say `run` prints them.
- **ST-M3. "`run` takes every input as an argument" isn't true.** `baseURL`
  is a package variable. Narrow the claim.
- **ST-M4. The fake server has two sets of names:**
  `newFakePD`/`script`/`requests` and `New`/`Script`/`Requests`.
  - **Fix:** move the whole description to file 14.
- **ST-M5. Smoke step 4 reads as if both commands exit 2.** Split it into
  4a (exit 0) and 4b (exit 2).
- **ST-M6. `runDetail`'s steps don't say which errors stop it.** They don't
  cover `context.Canceled`, and don't name the return value. Rewrite them as
  three rules.

### Nits

- **ST-N1. "Exactly one result" rule.** The wording is hard to parse.
- **ST-N2. A rationale sits under the wrong bullet.** The `Config` rationale
  is under `Stats()`.
- **ST-N3. "Reads `ratelimit-reset`, then `Retry-After`" is ambiguous.**
  Note that `Retry-After` isn't in PD's docs.
- **ST-N4. The 30 s / 10 s deadline test is muddled.**
- **ST-N5. Only one test says "plus jitter".** State that the test jitter is
  fixed.
- **ST-N6. "Our own context".** Say "the caller's context".
- **ST-N7. Unnamed values.** Name the three `include[]` values.
- **ST-N8. The `CountryCode` sentence is awkward.**
- **ST-N9. "To prove it gets removed".** Say "to verify it is removed".
- **ST-N10. "Clearest proof".** This is a subjective superlative.
- **ST-N11. "Guards against map order" overstates.** Say "detects any
  dependence on map iteration order".
- **ST-N12. Unverified `query` behavior is stated as fact.** This covers the
  fake's matching and the "Ops"/"DevOps" limitation.
- **ST-N13. The README security sentence is a fragment.** It also says
  "recommended" without saying who recommends it.
- **ST-N14. "Shouldn't contradict itself" is informal.**
- **ST-N15. The `incomplete` message differs from line 254.**
- **ST-N16. `id` and `fit()`.** Say that `id` doesn't go through `fit`'s
  truncation.
- **ST-N17. The heading "24a" breaks the numbering.**
- **ST-N18. "Defense in depth" is jargon.**

---

## Overlap between reviewers

| Issue | Raised by |
| :-- | :-- |
| SIGPIPE kills the process (breaks EPIPE → exit 0) | CB-B1, IR-M4 (also Stage 5 B6, Stage 7 A-M4) |
| CLI tests can't inject sleep or jitter | IR-B1, CB-M2 (also Stage 6 F3, Stage 5 A7) |
| `detail` on Ctrl-C | IR-M3, CB-M3, ST-M6 |
| `UseNumber` and URL construction | IR-M5, CB-M4, CB-M5 |
| Fake API in files 13 and 14, fixture paths | IR-M8, CB-M8, ST-M4 (also Stages 5, 6, 7) |
| Message formats and owners | IR-M2, IR-M6, CB-M9, CB-N11, ST-N15 |
| `onPage` on an empty page | IR-M7, CB-M9 |
| Smoke step 4 | IR-N3, CB-N1, ST-M5 (also Stage 6 F4) |
| Team ID checking and escaping | CB-M7, IR-M5 (also Stage 7 A-M3) |
| `main` vs `run` printing the candidates | ST-M2, CB-N3 |
