# Stage 9: Implementation Readiness Test (round 3)

* **Target:** `docs/designs/pagerduty_address_book.md`, the Detailed
  Implementation Plan (lines 1103–2112).
* **Date:** 2026-12-28
* **Mode:** a single-stage re-audit. This is the last re-run the process
  allows for this stage, so findings that are not fixed become accepted
  trade-offs. The three reviewers each made one pass, in parallel, with no
  prior context.
* **Reviewers:**
  * `egm-implementation-readiness` (IR), using
    implementation-readiness-standard
  * `egm-codebase-details` (CD), using implementation-readiness-standard
  * `egm-style` (ST), persona only
* **Earlier reports:**
  * `implementation_readiness_report_round1.md`
  * `implementation_readiness_report_round2.md`

| Reviewer | Verdict | Blocker | Major | Nit |
| :-- | :-- | :-- | :-- | :-- |
| egm-implementation-readiness | NOT READY | 0 | 5 | 6 |
| egm-codebase-details | NOT READY | 0 | 5 | 5 |
| egm-style | Ready after 2 Majors | 0 | 2 | 18 |

> **Resolution (2026-12-28):** all 9 Majors and the nits were applied to the
> design doc as proposed in `goldfish_review_report.md`. The review is
> concluded.

## Summary

**Verdict: no Blockers. 9 Majors remain, after merging duplicates.** Each
one takes a few lines to fix. None changes the design.

**Round 2's three Blockers are confirmed fixed.** All three reviewers
re-did the arithmetic with 100 ms of jitter and the base wait shown in the
wait line, and every figure is right:

* **CUJ 4:** 20.1 s, shown as `20s`.
* **CUJ 5:** 15.4 s, shown as `15s`.
* **CUJ 9:** 64.4 s, shown as `1m4s`, with 7 IDs skipped.
* **Deadline cases:** a reset of 50 fails after 3 attempts. A reset of 60
  fails after 2.
* **10,000 cap:** the last request is `offset=9900`.

The reviewers also re-checked the Go standard library and PD API claims and
found them right. The one exception is 🟡3, which the main session checked
and confirmed.

---

## 🟡 Majors

**🟡1. The live paging test counts one request too many.** (IR-M1, ST-M2,
CD-M2)
- **Where:** lines 1767–1773.
- **Problem:** the `total=true` lookup uses the same client, so
  `Stats().Requests` is `ceil(total/7) + 1`. Also, `&page` has no type, and
  `usersPage` has no `Total` field.
- **Fix:** do the `total` lookup on a separate client. Decode it into
  `struct{ Total int }` with the tag `json:"total"`. Then check that the
  requests made by `ListUsers` equal `ceil(total/7)` and are more than 1.
  Reword the note about the last page: an empty page with `more=false` ends
  normally.

**🟡2. The fake doesn't say when it sends `x-request-id`, or what an unknown
user returns.** (IR-M2, CD-M3)
- **Problem:** the exact STDERR lines depend on both. CUJ 3 needs PD code
  2100 and a request ID. CUJ 9's expected line has no request ID.
- **Fix:** every normal response sets `x-request-id: fake-<n>`, where `<n>`
  counts requests from 1. Scripted responses carry only the headers in
  `Response.Header`. An unknown `/users/<id>` returns 404 with
  `{"error":{"message":"Not Found","code":2100}}`. Write the exact expected
  lines for CUJ 3, 5 and 9 with those values. Mark the request IDs in the
  Technical Plan's CUJs as illustrative.

**🟡3. `User.ContactMethods` has no JSON tag, so contact methods never
decode.** (CD-M1; checked by the main session)
- **Problem:** `encoding/json` ignores case but not underscores.
  `contact_methods` never fills `ContactMethods`, so every `list` row would
  have empty contact cells. The golden files would then record that.
- **Fix:** give every field's tag in `User` and `ContactMethod`. The one
  that matters is `json:"contact_methods"`.

**🟡4. `Pass` and `Repeat` can't be built from the `Response` struct as
written.** (CD-M4, ST-N6)
- **Problem:** `Response` has no field to mark "pass" or "repeat". It holds
  an `http.Header` map, so `r == Pass` doesn't compile. The CUJ test entries
  also use shorthand that doesn't match the function signatures.
- **Fix:** add an unexported `kind` field (normal, pass, repeat). Then
  `var Pass = Response{kind: pass}`, and `Repeat` returns a copy with
  `kind: repeat`. Write the CUJ calls as real Go, for example
  `pdtest.Repeat(pdtest.Response{Status: 503})`.

**🟡5. Errors while reading the body aren't classified.** (CD-M5)
- **Problem:** a timeout or reset while reading the body isn't a
  `*url.Error`, so "the inner error of `*url.Error`" doesn't cover it. Its
  retry status is also undefined.
- **Fix:** a body-read error, other than our own cancellation, is a
  network error: it is retried, `NetErr` is set to the error, and `Status`
  is the response's status. A body over 10 MiB is `ErrDecode` whatever the
  status.

**🟡6. What happens on a STDOUT write error isn't defined.** (IR-M3)
- **Fix:**
  - In `list`, use the existing "list incomplete" or "list failed" line,
    with the writer's error as `<cause>`.
  - In `detail`, a writer error is returned at once with
    `pdab: detail: <err>` (add that row to the messages table), and the
    exit code is 3.
  - Give the write-error test its exact expected line.

**🟡7. How "retried" is counted in stats is ambiguous.** (IR-M4)
- **Fix:** an attempt counts as retried only when a wait follows it.
  `Backoff` is the sum of the actual waits, jitter included. Worked
  example: five 503s give `attempts=5 ok=0 retried=4 (429=0, 5xx=4,
  network=0)` and `backoff total=15.4s`.

**🟡8. Some messages have no test, although the Verification Plan requires
one for every message.** (IR-M5)
- **Fix:** add these tests:
  - the reference warning, with a script that returns stubs;
  - "stopped after PB was rejected; skipped 1 remaining IDs" (a 401 on the
    second of three IDs);
  - "list failed" for a team check that ran out of retries;
  - every `detail` ID failing: exit 1, and only the CSV header on STDOUT.

**🟡9. The Tier 3 cut lists are incomplete.** (ST-M1, IR-N6)
- **Fix:** list every item that goes with each cut, or say "keep the code
  that carries the value through, remove only the flag and its tests". For
  `--file`, state the replacement rule: `--id-list` becomes required, and
  when it is missing the error is `no IDs given`.

---

## 🟢 Nits (merged)

* **Order of checks** (IR-N1, CD-N3): `checkIDs("team", …)` runs as step 4
  of `parseList`, and only when `--team-id` was given.
  * Whether `--id-list ""` counts as given is decided with `Visit`. (IR-N2)
* **`runDetail`:** any other error (for example `ErrInvalidID`) prints
  "detail ID failed" and is returned. (IR-N3)
* **Output tests** (IR-N4, CD-N4):
  * Fixture maps are converted to `pd.User` by JSON marshal, then
    unmarshal.
  * The accessors return records with `_owner` already removed.
  * Say which fixture users each golden file uses.
* **Live detail test:** it stops after one page by having `onPage` return
  a sentinel error. (IR-N5)
* **Help text source** (CD-N1): each command has a hand-written usage
  string. The flag set's output stays `io.Discard`.
* **`usagef`** returns `&usageError{…}`, and `Error()` has a pointer
  receiver. (CD-N2)
* **Golden files:** `-update` is run as `go test ./internal/output
  -update`. (CD-N5)
* **Transport steps** (ST-N4, ST-N5):
  * Add the step "send with `HTTP.Do`".
  * Split the cancellation rule into its two cases.
  * Say where `base` comes from.
  * The local `waited` is copied into `APIError.Waited`, and is added to
    `Stats.Backoff`.
* **Wording in `main.go` and the CUJ tests** (ST-N1, N2, N3, N18):
  * "passes `run`'s return value to `os.Exit`";
  * `errors.Is(err, context.Canceled)`;
  * "an unrecognised first argument";
  * keep each exact expected line on one source line.
* **Terms** (ST-N7): use "table mode" everywhere. Tier 1 `detail` is "table
  mode, unaligned"; Tier 2 is "table mode, aligned per user".
* **Fake server wording** (ST-N8): `include[]` is decided per field.
* **File 23** (ST-N9, N10): rewrite the row-builder sentence. Change "fix
  the column widths" to "pin".
* **Sort order** (ST-N11): list the group order explicitly, `id` through
  `push`.
* **Remove filler** (ST-N12, N14): "the visible outcome we want" and the
  calendar-history note.
* **Live-test files** (ST-N13): move the "Both files run with …" sentence
  out of 19a.
* **Verification Plan** (ST-N15, N16, N17):
  * Say the coverage gate applies "unless cut".
  * Smoke step 3 also passes with `0 0`.
  * Put 19a and the rest of the README in tiers.
