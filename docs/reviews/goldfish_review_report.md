# Goldfish review resolution: Stage 9, round 3

* **Source:** `implementation_readiness_report.md` (round 3)
* **Target:** `docs/designs/pagerduty_address_book.md`
* **Date:** 2026-12-28
* **Round 2 resolution:** `goldfish_review_report_round2.md`

Nothing needs an author decision this time. No finding is contested.

## Proposed fixes

| # | Finding | Class | Edit |
| :-- | :-- | :-- | :-- |
| 🟡1 | Live paging request count | PROPOSE FIX | Read `total` on a second client into `struct{ Total int }` (tag `json:"total"`). The paging client's `Stats().Requests` must equal `ceil(total/7)` and be more than 1. Reword the last-page note. |
| 🟡2 | Fake `x-request-id` and unknown user | PROPOSE FIX | Normal responses set `x-request-id: fake-<n>`, where `<n>` counts requests from 1. Scripted responses carry only their own headers. An unknown `/users/<id>` returns 404 with code 2100. The CUJ 3, 5 and 9 tests get exact lines built from these. The Technical Plan's request IDs are marked illustrative. |
| 🟡3 | Missing JSON tags | PROPOSE FIX | Give every tag in `User` and `ContactMethod`, including `json:"contact_methods"`. |
| 🟡4 | `Pass`/`Repeat` representation | PROPOSE FIX | Add an unexported `kind` field. `var Pass = Response{kind: pass}`. `Repeat` returns a copy with `kind: repeat`. Write the CUJ test calls as real Go. |
| 🟡5 | Body-read errors | PROPOSE FIX | A body-read error, other than our own cancellation, is a retryable network error, with `NetErr` and `Status` set. A body over 10 MiB is `ErrDecode`, whatever the status. |
| 🟡6 | STDOUT write errors | PROPOSE FIX | `list` uses the existing incomplete/failed lines, with the writer's error as `<cause>`. `detail` adds the message `pdab: detail: <err>` and exits 3. The test gets an exact line. |
| 🟡7 | Stats "retried" | PROPOSE FIX | An attempt counts as retried only when a wait follows it. `Backoff` is the sum of the actual waits. Add the worked example: five 503s. |
| 🟡8 | Messages with no test | PROPOSE FIX | Add four CLI tests: reference warning; "was rejected" stop; team check out of retries; every `detail` ID failing. |
| 🟡9 | Tier 3 cut lists | PROPOSE FIX | Each cut removes the flag, its checks, messages and tests, and keeps the code that carries the value through. For `--file`: `--id-list` becomes required, and when it is missing the error is `no IDs given`. |

## Nits

Every nit in the report is PROPOSE FIX as written there. Most are wording.
These four are small API pins:

* `usagef` returns a pointer;
* each command has a hand-written usage string;
* the accessors strip `_owner`;
* golden files are regenerated with `go test ./internal/output -update`.
