# pdab: a PagerDuty address book

`pdab` is a read-only command-line address book built on the PagerDuty (PD)
REST API v2. It is written in Go with only the standard library.

It was built for an interview exercise that asks for two things: a way to
list all users, and a way to show all details for a chosen user, including
first name, last name and contact methods (SMS, email, phone). Working
features are taken for granted; the effort went into **error handling and
the trade-offs behind each decision**. The full design, including the
alternatives that were rejected, is in
[`docs/designs/pagerduty_address_book.md`](docs/designs/pagerduty_address_book.md).
The API research behind it is in
[`docs/pagerduty-api-notes.md`](docs/pagerduty-api-notes.md).

## Quick start

```sh
go build -o pdab ./cmd/pdab

# Recommended: 1Password puts the key in the environment of the one command.
op run --env-file=pd.env -- ./pdab list        # pd.env: PAGERDUTY_API_TOKEN=op://…
# or
PAGERDUTY_API_TOKEN="$(op read 'op://…')" ./pdab list

./pdab detail --id-list PABC123,PDEF456
go test ./...
```

## Usage

```text
pdab list   [--query TEXT] [--team-id ID] [--page-size N] [--format table|csv] [--stats]
pdab detail (--id-list ID[,ID ...] | --file PATH|-) [--format table|csv] [--stats]
pdab help | -h | --help
```

| Flag | Command | Default | Meaning |
| :-- | :-- | :-- | :-- |
| `--query TEXT` | list | none | Passed to PD's `query` parameter unchanged. |
| `--team-id ID` | list | none | Only that team's members. The team is checked first; see below. |
| `--page-size N` | list | 100 | Users per request, 1–100. Small values exercise paging. |
| `--id-list IDS` | detail | none | User IDs separated by commas or whitespace. |
| `--file PATH` | detail | none | IDs, one or more per line. `-` reads STDIN. Blank lines and `#` lines are skipped. |
| `--format F` | both | `table` | `table` (aligned columns) or `csv`. |
| `--stats` | both | off | Print a request-timing summary to STDERR at the end. |

The API key comes only from the `PAGERDUTY_API_TOKEN` environment variable.
Every ID must contain only letters and digits.

Piping `list` into `detail`:

```sh
./pdab list --format csv | tail -n +2 | cut -d, -f1 | ./pdab detail --file -
```

## Departures from the spec

* **No first/last name split.** PD stores one `name` field. Neither the REST
  API nor SCIM has separate first and last names, and any split rule
  ("last space") gets real names wrong: "King Jr.", "van der Berg",
  family-name-first order, bot accounts. The tool shows `name` as stored.
* **Login email vs contact emails.** `login_email` is the account's `email`
  field. Email *contact methods* are separate records and are shown as
  `contact_email`.
* **No push methods in `list`.** `detail` shows them.
* **No calendar feed URLs.** PD returns `http_cal_url` and `web_cal_url` as
  top-level fields when asked, and unasked when the key belongs to the user
  being fetched. Anyone holding them can read that user's on-call calendar,
  so the tool never asks for them and removes them before printing.

## Output formats

### `list`

One row per user: `id`, `name`, `login_email`, `phone`, `sms`,
`contact_email`. Rows are printed as each page arrives, after the header.

* **Table mode** uses fixed widths (name 24, login_email 32, phone 24,
  sms 24, contact_email 32). A longer value is cut and ends in `>`. IDs are
  never cut. An empty cell prints `-`.
* **CSV mode** is never truncated. Empty cells are empty.
* **Contact cells** hold every method of that type, in PD's order:
  `label:value;label:value`. A backslash escapes `\`, `;` and `:`. Phone
  and SMS values are `+<country code> <number>`, or the number alone when the
  country code is 0.

  ```text
  Work\; main\: desk:user05@example.com      label "Work; main: desk"
  Mobile:+1 2025550101;Desk:2025550102       two phones
  ```

### `detail`

Long form: one `user_id, field, value` row per field, for every field PD
returns, including undocumented ones (`billed`, `locale`). Nested values
become paths such as `teams[0].name`. Contact methods are grouped as
`contact_email[i].*`, `phone[i].*`, `sms[i].*`, `push[i].*`. In table mode
the field column is aligned within each user's block, and blocks are
separated by a blank line.

### STDOUT is complete only when the exit code is 0

`list` streams, so a failure on page 5 leaves pages 1–4 on STDOUT; STDERR
says how many users were printed. Scripts should use `set -o pipefail` or
check the exit code.

If the reader closes the pipe early (`pdab list | head`), the process is
ended by SIGPIPE and the shell reports **141**. That is standard Unix
behavior and means the reader stopped, not that `pdab` failed.

## Error handling

### Retries

Requests are sent one at a time, as PD asks. Every request goes through one
transport function.

| Outcome | Action |
| :-- | :-- |
| 2xx | Done. |
| 429 | Retry after `ratelimit-reset` seconds (else `Retry-After`, else back-off), clamped to 1–60 s. |
| 502, 503, 504, network error, timeout | Retry with back-off: 1, 2, 4, 8 s. |
| 401, 403 | Stop the run: the key is wrong or lacks permission. |
| 404 | Fail this request. |
| anything else (including 500) | Fail this request, with PD's message or the start of the body. |

* Up to 5 attempts and 2 minutes per request, with 0–500 ms of jitter added
  to every wait. These are constants, not settings.
* Every wait is announced on STDERR, and Ctrl-C ends a wait at once.
* **Circuit breaker.** Once one request runs out of retries, every later
  request in the run fails at once with no network call. A blocked key costs
  one request's 2 minutes per run, not 2 minutes per remaining ID. It never
  resets within a run: running the command again is the retry.

### Exit codes

| Code | Meaning |
| :-- | :-- |
| 0 | Success; STDOUT is complete. |
| 1 | `detail` finished, but at least one ID failed (not found, bad response). |
| 2 | Usage error: bad flags, an invalid ID, no API key, or a team that doesn't exist. Nothing was fetched. |
| 3 | Fatal: the key was rejected, retries ran out, paging failed, or STDOUT couldn't be written. STDOUT may be partial. |
| 130 | Interrupted (Ctrl-C or SIGTERM). |
| 141 | The reader closed the pipe (SIGPIPE), set by the OS. |

### Example STDERR lines

```text
pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /users
pdab: list incomplete: printed 20 users before error: gave up after 5 attempts in 15s; last: server error (HTTP 503, request id …)
pdab: detail PBAD: not found (HTTP 404, PD code 2100, request id …)
pdab: detail: 1 of 3 IDs failed
pdab: detail PC: gave up after 5 attempts in 1m4s; last: rate limited (HTTP 429, PD code 2020, request id …)
pdab: detail: stopped after PC gave up; skipped 7 remaining IDs
pdab: list: team not found: PTEAMO1 (HTTP 404, PD code 6001, request id …)
pdab: list: API key rejected (HTTP 401, request id …); check PAGERDUTY_API_TOKEN
pdab: invalid user ID "..": IDs may contain only letters and digits
```

The full message table, with the exact template for each line, is in the
design doc under "Messages on STDERR".

### Two PD behaviors the tool guards against

* `GET /users/` with an **empty ID returns the whole user list** with HTTP
  200. A stray comma would otherwise print the list as if it were one user.
  Empty entries are dropped, IDs are checked, and a single-user response
  without a `user` object is treated as an error.
* An **unknown team in `team_ids[]` returns an empty list** with HTTP 200.
  `--team-id` therefore checks the team with `GET /teams/{id}` first, so a
  typo is "team not found" (exit 2), not an empty team (exit 0).

## Trade-offs

| Decision | Rejected alternative | Why |
| :-- | :-- | :-- |
| Show `name` as stored | Split into first/last | PD has one field; any split rule is wrong for some real users. |
| CLI with table/CSV | HTTP server, JSON | The time went into the graded error handling, not more ways to show the same data. |
| PD `id` as the only selector | Cache, line numbers | IDs are already stable; a cache needs staleness rules. |
| `detail` prints every field | `--include/--exclude` | PD returns undocumented fields; long form can be filtered with `grep`. |
| Stream `list` per page | Buffer until success | A failure on page 5 shouldn't discard four good pages; exit 3 marks it incomplete. |
| Contact values in `list` | Counts only | The list call returns full contact methods at no extra cost. |
| One row per user, with a cell grammar | One row per contact method | Keeps "one row per user"; the grammar is documented and round-trip tested. |
| IDs in `--id-list` / `--file` | Positional IDs | Go's `flag` stops at the first non-flag, so `detail PA --format csv` would send `--format` as an ID. |
| Key from the environment only | `--api-key` flag | A flag shows the key in `ps` and shell history. |
| `--team-id` only | `--team-name` | Name search needs matching and ambiguity rules; "ops" matches "DevOps". |
| `encoding/csv` | `gocarina/gocsv` | No gain for quoting, and it works against per-page streaming. |
| Hand-written client | `go-pagerduty` | The retry and paging behavior being graded should be visible and tested. |
| `--stats` timing | Go benchmarks | Benchmarks measure this code, not PD; probing PD's limit could lock the key. |
| One request per `detail` ID | Re-list everyone for large selections | Not worth a second code path at this tool's sizes. |
| Serial requests | Parallel | PD asks for serial requests; parallel ones hit the limit sooner. |
| Circuit breaker | Each ID retries on its own | A run should give up once, not once per remaining ID. |
| Reject bad IDs | Strip bad characters | Stripping could turn a typo into someone else's real ID. |

## Security notes

* **API key:** read only from `PAGERDUTY_API_TOKEN`, trimmed, and only ever
  written into the `Authorization` header. It is never logged and never
  appears in an error message (tested). `op run` keeps it out of shell
  history and the process list.
* **Calendar feed URLs:** never requested, and removed at any depth before
  output, because they work as credentials.
* **IDs:** only `[A-Za-z0-9]` is accepted, so no input can change the request
  path or query.
* **Control characters** from response bodies are replaced with spaces
  before they reach the terminal.
* **Test fixtures are invented.** No real names, emails or numbers from the
  live account are committed.

## Known limitations

* **Offset paging can drift.** A user added or removed during a listing can
  be skipped or seen twice; duplicates are removed by `id`.
* **10,000-user cap** per query, PD's own limit on offset paging. The tool
  stops with "truncated at 10,000 users; narrow with --query or --team-id".
* **`query` matching is undocumented.** PD says only that it filters on
  records "whose name matches the query".
* **Wide characters** (for example CJK) count as one column, so table
  alignment can slip for them.
* **CSV formula injection.** A value starting with `=`, `+`, `-` or `@` can be
  run as a formula if the CSV is opened in a spreadsheet. A `--csv-safe` flag
  is not built, because it would alter every `+1 …` phone number for scripts.
* **`detail` costs one request per ID.**
* **A value that really ends in `>`** looks truncated in table mode.
* **SIGTERM** exits 130, the same as Ctrl-C.

## Testing

```sh
go test ./...                    # offline: no network, no key
go test -race ./...
go test -cover ./internal/...    # internal/pd ≈ 91%, internal/output ≈ 94%
PAGERDUTY_API_TOKEN="$(op read 'op://…')" go test -tags live ./internal/pd
```

* **Offline tests** run against `internal/pd/pdtest`, a fake PD server that
  implements offset paging, includes and reference stubs over hand-written
  fixtures, and returns scripted failures (status, headers, body, delay). A
  fake clock makes the back-off and deadline tests instant and exact.
* **What they cover:** every row of the retry table, the 2-minute deadline,
  the circuit breaker, paging (duplicates, stalls, the 10,000 cap), ID
  validation, the cell grammar round trip, detail flattening and order,
  golden files for both formats, one CLI test per user journey, and every
  exit code and STDERR message.
* **Live tests** (`-tags live`) page through the real account at page size 7
  and check the count against PD's `total`, and fetch one user to check the
  includes and the calendar-field removal. They print no personal data.
* **Not tested:** a real 429 from PD (deliberately hitting the limit could
  lock the key), and EU-region accounts.
* Golden files are regenerated with `go test ./internal/output -update` and
  reviewed by hand.

## What I'd do next

* Read `ratelimit-remaining` and slow down before PD sends a 429.
* Go past the 10,000-user cap by splitting the query (for example by team).
* Count wide characters as two columns when aligning.
* Add the opt-in `--csv-safe` flag described above.
* Add a `--region eu` option for EU accounts.

# Further Notes
I used this exercise as an opportunity to become familiar with using the "Elephant-Goldfish" model of AI harness with Claude. See https://github.com/google/elephant-goldfish-model for details. The full process was definitely overkill (as expected) for this exercise, but still worthwhile to become a bit familiar with the process.