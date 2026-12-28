# EGM brainstorm progress: PagerDuty address book

* **Author:** Kurt Andersen
* **Status:** EGM brainstorm finished on 2026-12-28. The final brief is
  `concepts_brief.md`. Next step: `/egm:egm-draft`.

## The exercise

Build an address book on the PagerDuty users API in about an hour:

- List all users.
- Show all the details for a chosen user: first name, last name, and contact
  methods (sms, email, phone).
- Include whatever tests seem needed.

The interviewer will mostly judge **error handling and trade-offs**. Basic
functionality is assumed.

## Decided (simplified scope, 2026-12-28)

- **Language:** Go. CLI only.
- **Output:**
  - Data goes to STDOUT, as either space-aligned columns or CSV.
  - Errors and diagnostics go to STDERR, with a non-zero exit code on failure.
- **Identifiers:** PagerDuty's own user `id`. The tool adds no identifiers of
  its own.
- **Names:** show PagerDuty's single `name` field as stored. No splitting.
  - Have an answer ready for the reviewer, since the spec lists "first/last
    name": PagerDuty stores one name field, and splitting it guesses wrong for
    many real names.
- **List command:** pages through `/users`.
  - `--query` is passed straight through to PagerDuty's `query` parameter.
  - A command-line option lowers the page size so paging can be tested.
- **Detail command:**
  - Takes IDs as space-separated arguments, or from a file with one ID per
    line.
  - Shows every field except `calendar_urls`.
- **Contact methods in CSV:** all of a user's contact methods go in one cell,
  which needs a second level of parsing. A user with no contact methods is
  still listed.
- **Rate limits:**
  - On a 429, wait `ratelimit-reset` seconds, or back off exponentially when
    that header is missing.
  - Send requests one at a time.
  - See `docs/pagerduty-api-notes.md`.
- **Testing:**
  - Unit tests run against recorded API responses.
  - Paging is tested against the live API, using the small page size.
  - Benchmarks are also planned. Objection raised: Go benchmarks measure your
    own code, not PagerDuty's limits.
- **Removed:** the HTTP server, JSON output, line numbers, the cache and stale
  handling, name splitting, and `--include` / `--exclude`.

## Open: resume here

See the latest chat turn. Proposed defaults are waiting for confirmation:

- Format inside the contact-method cell, and how to escape special
  characters.
- How to print a user's nested fields (teams, notification rules) in aligned
  and CSV output.
- Which `include[]` values the detail fetch requests.
- When some IDs fail, report each failure on STDERR, keep going, and exit
  non-zero at the end.
- Can the ID file be `-` (STDIN)? Remove duplicate IDs, and skip blank lines
  and `#` comment lines.
- Which columns the list shows.

## Live probe, still blocked

The 1Password CLI is installed but not linked to the desktop app. Turn on
1Password → Settings → Developer → "Integrate with 1Password CLI". The key is
at `op://KA-Agents/PD-interview/credential`. One call to
`/users?limit=2&include[]=contact_methods` will show:

- whether `ratelimit-*` headers come back on 200 responses;
- the real fields in a user record;
- how contact methods look, such as whether `country_code` is a separate
  field.

## Next EGM steps

Confirm the defaults, then show the readiness gate ("Review with
Goldfishes"), run the 7-lens Goldfish review, and write `concepts_brief.md`.
