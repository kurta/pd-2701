# Goldfish review resolution: Stage 9, round 2

* **Source:** `implementation_readiness_report.md` (round 2)
* **Target:** `docs/designs/pagerduty_address_book.md`
* **Date:** 2026-12-28
* **Classes:**
  * PROPOSE FIX: apply the edit described.
  * ESCALATE: needs the author's decision.
  * CONTEST: the finding is wrong.
  * DECLINE: valid, but not worth changing.

## Escalated (author decision)

**🔴2. Wait-line seconds.**
* **Option A, show the base wait before jitter** (the main session prefers
  this one): CUJs 4 and 5 stay as written (`waiting 20s`, then 1/2/4/8 s).
  Jitter is at most 0.5 s, so the printed number never misleads a user. It
  also makes test expectations independent of jitter.
* **Option B, round the full wait to the nearest second:** this gives the
  same numbers while jitter is under 500 ms, but it couples the printed text
  to the jitter function.

Either way, the "gave up after … in `<t>`" time is defined as the sum of the
actual waits (`Waited`), rounded to the second. The CUJ 5 and CUJ 9 numbers
are recomputed to match.

## Proposed fixes

| # | Finding | Class | Edit |
| :-- | :-- | :-- | :-- |
| 🔴1 | List header trigger | PROPOSE FIX | `ListUsers(ctx, f, pageSize, onFirstPage func() error, onPage func([]User) error)`. `onFirstPage` is called once after the first successful response, before any `onPage`, even if the page is empty. `runList` writes the header there and sets `headerPrinted`. An empty first page with `more=true` therefore gives "list incomplete: printed 0 users …". Add CLI tests for zero users (header only, exit 0) and for a stalled first page. |
| 🔴3 | Deadline test arithmetic | PROPOSE FIX | Use `ratelimit-reset: 50`: two 50.1 s waits, then fail after attempt 3. Add the case `60` → fails after attempt 2 with one wait. |
| 🟡4 | `internal/pd` test package | PROPOSE FIX | Files 13, 15–18 are `package pd`. `newTestClient(t, srv) (*Client, *pdtest.Clock, *bytes.Buffer)`. |
| 🟡5 | Fake clock unreachable from the CLI tests | PROPOSE FIX | Move it to `pdtest.Clock` with `NewClock()`, `Sleep`, `Now` and `Waits`. |
| 🟡6 | Phase 1 doesn't build | PROPOSE FIX | Move files 12 and 18 into Phase 1. |
| 🟡7 | Help, parse errors, `usageError` | PROPOSE FIX | `type usageError struct{msg string}` with `usagef`. `fs.Parse` errors are wrapped with `usagef`, and the flag set's buffer is discarded. `run` checks `flag.ErrHelp` first, prints the subcommand usage to STDOUT and returns 0. Add a test for an unknown flag. |
| 🟡8 | `--file` opening | PROPOSE FIX | Add `runEnv.Open` (set to `os.Open` in `main`) and the usage message `cannot read --file "<path>": <err>`. `scanner.Err()` uses the same message. |
| 🟡9 | Ctrl-C output | PROPOSE FIX | `runList` and `runDetail` print nothing on cancellation. `run` prints `pdab: interrupted`, then the stats lines. General order: the error line, then stats. |
| 🟡10 | Live `total` | PROPOSE FIX | Split into `live_internal_test.go` (package `pd`, calls `get` with `total=true`) and `live_test.go` (package `pd_test`, the `FlattenUser` check). |
| 🟡11 | Script "503 on page 3" | PROPOSE FIX | Add `pdtest.Pass` (normal behavior for one slot) and `func Repeat(r Response) Response` (which repeats `r` forever). CUJ 5 becomes `Script("/users", Pass, Pass, Repeat(503 response))`. |
| 🟡12 | Request log headers | PROPOSE FIX | Add `Request.Header`, cloned while holding the mutex. |
| 🟡13 | Fixture loading | PROPOSE FIX | Accessors return `map[string]any` or `[]map[string]any`, decoded with `UseNumber`. Reference stubs are built by the fake from the full record; `user_refs.json` is dropped. The owner is marked with `"_owner": true`, which is stripped before serving. Calendar fields are stripped from every other fixture unless the include is sent. `list_test` converts fixtures with marshal, then unmarshal into `[]pd.User`. |
| 🟡14 | Message templates still inexact | PROPOSE FIX | Write out every template in full. One reason phrase everywhere: `rate limited (HTTP 429)`, `server error (HTTP 503)`, `network error: <cause>`, where `<cause>` is `*url.Error`'s inner `Err` so that no URL is printed. Spell out the `ErrUnexpectedStatus` and `ErrDecode` branches with examples. Add the missing usage texts. |
| 🟡15 | `ErrDecode` without a request ID | PROPOSE FIX | `get` calls an optional `validate() error` method on `out` after decoding. `GetUser`'s envelope returns `no "user" object` from it. |
| 🟡16 | Guard error type | PROPOSE FIX | `ErrInvalidID` sentinel, mapped to exit 2, with the text `invalid ID "<id>"`. |
| 🟡17 | CUJ 9 response not pinned | PROPOSE FIX | Use `Repeat(429, ratelimit-reset: 16, PD 2020 body)` on `/users/PC` and every path after it. 10 IDs. Give the literal wait lines and failure lines (recomputed under 🔴2). |
| 🟡18 | Transport step order and fallback | PROPOSE FIX | The cancellation check comes first. The order `ratelimit-reset` → `Retry-After` → back-off is spelled out. Add the test `abc` + `Retry-After: 7`. |
| 🟡19 | `FlattenUser` keys | PROPOSE FIX | A reference type is grouped as its base type. The sort key is group rank, then type name for unknown types, then numeric index, then sub-path, with indexes compared as numbers everywhere. `warnings` holds field names. |
| 🟡20 | Table header lines | PROPOSE FIX | `list` table mode prints a header line of column names, padded like the rows. `detail` table mode prints no header. Trailing spaces are trimmed from every table line. |
| 🟡21 | `runDetail` steps | PROPOSE FIX | Add `Begin` and `Flush`, the `<why>` mapping and the rule for leaving the stopped line out. `var errDetailPartial` goes in `main.go`. |
| 🟡22 | Tier boundaries | PROPOSE FIX | Tier 1 `detail` table output is unaligned rows with two-space separators. List what is removed with each Tier 3 cut, and name the exact-string checks that replace the golden files. |

## Nits

| Nit | Class | Edit or reason |
| :-- | :-- | :-- |
| `defer stop()`; SIGTERM exit code | PROPOSE FIX | Add `defer stop()`. Document that SIGTERM also exits 130 (one code for "interrupted"). |
| Close `resp.Body` per attempt; fake `Delay` honors the request context; explicit `/users/` route; `Server.Close()`; page shape; 10 MiB limit → `ErrDecode` | PROPOSE FIX | Mechanical additions. |
| Sentinel representation; `TeamNotFoundError` unwraps to its `APIError`; the open-circuit error's fields | PROPOSE FIX | State each one. |
| Order of checks; usage text is free-form and not compared | PROPOSE FIX | State both. |
| Live-test command, `include[]` names, "first user", `requests=10`, `0s` | PROPOSE FIX | Wording. |
| Live paging ends exactly on `total` | DECLINE | `more=false` on the last page is PD's documented behavior. The boundary is worth keeping as a test. Add one line to the known limitations: if it fails, it reports a stall rather than passing quietly. |
| `fit` at exactly the width; one space per tab/CR/LF in labels and values | PROPOSE FIX | State both. |
| Markdown and wording nits (code span split across a line, `country_code` sentence, "most-graded", "still be writing", subjective golden-file sentence, table cell) | PROPOSE FIX | Rewrite. |
| Renumber file "24a" and shorten long headings | DECLINE | Renumbering breaks references in the review reports for no change in meaning. |
| File 28 partly stale | PROPOSE FIX | Drop the calendar item, which is already done. Markers become "**Confirmed (live probe, 2026-12-28)**". |
| `-h` "exits"; "after filtering" | PROPOSE FIX | Wording. |

No findings are contested.
