# PagerDuty API notes: rate limits, paging, user names

Research notes for the address-book tool. Gathered 2026-12-18 from PagerDuty's
public developer documentation. Items marked **unverified** have not yet been
checked against the live test account.

## Rate limits

Source: <https://docs.pagerduty.com/developer/rest-api-rate-limits>

### Limits

| Credential type          | Limit                                             |
| :----------------------- | :------------------------------------------------ |
| Account API key          | 960 requests per minute, per key                  |
| User API key             | 960 requests per minute, per user (shared across all of that user's keys) |
| App OAuth token (as app) | 960 requests per minute, per authorized account   |
| User OAuth token         | 960 requests per minute, per user the app acts as |

- Some endpoints have extra limits of their own, listed on each endpoint's
  reference page. When one applies, the headers below report whichever limit
  is closest to running out.
- The docs don't say whether the one-minute window is fixed or sliding.
  `ratelimit-reset` tells you when it resets either way.

### Response headers

| Header                | Meaning                                         |
| :-------------------- | :---------------------------------------------- |
| `ratelimit-limit`     | Requests allowed in the current window          |
| `ratelimit-remaining` | Requests left before limiting starts            |
| `ratelimit-reset`     | Seconds until the window resets                 |

**Confirmed (live probe, 2026-12-28):** these headers come back on normal 200
responses from `/users`, not only on 429 responses.

### What a 429 looks like

- HTTP status `429 Too Many Requests`.
- Body: `{"error": {"message": "Rate Limit Exceeded", "code": 2020}}`.
- Documented example headers: `ratelimit-limit: 960`, `ratelimit-remaining: 0`,
  `ratelimit-reset: 20`.
- **In rare cases a 429 arrives without the headers or the body.** The client
  must not assume either is present.
- The docs don't mention `Retry-After`. Read `ratelimit-reset` instead.

### PagerDuty's guidance to clients

- After a 429, slow down. To control the delay precisely, wait
  `ratelimit-reset` seconds before retrying.
- Send requests **one at a time** for a given token. Don't run them in
  parallel.
- Avoid heavy polling. Use webhooks to get notified of changes instead.
- No backoff algorithm (exponential, jitter) is prescribed.

### Retry policy for this tool

1. On a 429 with `ratelimit-reset: N`, sleep N seconds plus a small random
   jitter, then retry.
2. On a 429 without the header, use capped exponential backoff with jitter.
   Start at 1 s, double each time, and stop at 30 s.
3. Give up after a fixed number of attempts, or when a total deadline passes.
   Return an error that says the request was rate limited and how long the
   tool waited.
4. On a successful response, if `ratelimit-remaining` is present and low,
   space out the next requests instead of waiting for a 429. This is optional.
5. Send every request one after another, never in parallel, as PagerDuty
   asks.

At 960 requests per minute, listing users costs one request per 100 users. A
normal run of this tool won't come close to the limit. The retry code matters
because the key may be shared with other tools, not because this tool is
heavy.

## Paging

Source: <https://docs.pagerduty.com/developer/pagination>

`/users` uses classic offset paging:

- `limit`: page size. Default 25, maximum 100.
- `offset`: index of the first record to return.
- **`offset + limit` cannot exceed 10,000.** Past that, the API returns HTTP
  400. You can't list more than 10,000 users this way. Above that you would
  have to split the request with filters, such as the `query` parameter.
- `more`: `true` while more records remain. Keep fetching until it is `false`.
- `total`: `null` unless the request includes `total=true`. Leaving it out
  gives the fastest responses.

Cursor paging (`cursor`, `next_cursor`) exists but the docs list only
`/audit/records` as using it. It doesn't apply to `/users`.

### Effect on this tool

- Offset paging over data that changes between requests can skip or repeat a
  record. A user added or removed while you're on page 1 moves every later
  record over by one. **Deduplicate by user `id`.** Expect that a user can be
  missed during a concurrent change, and say so in the tool's help text.
- The `--page-size` option (for testing) must allow values down to 1 so paging
  can be exercised on a small account.
- Stop at the 10,000 cap with a clear error, instead of letting it surface as a
  raw HTTP 400.
- **Confirmed (live probes, round 2):** `GET /users/` with an empty ID returns
  the user list, and an unknown `team_ids[]` value returns an empty 200. See
  "Live probe results, round 2" below.
- **Confirmed (live paging test, 2026-12-28):** with 49 users at page size 7,
  PD sends `more=false` on the seventh page, which ends exactly at `total`.

## User names

Sources:
<https://docs.pagerduty.com/developer/api/reference/rest/users/get-user>,
<https://support.pagerduty.com/main/docs/scim-user-provisioning>,
<https://docs.pagerduty.com/developer/api/reference/scim/users/create-user>

- The user record in the REST API has a single `name` string (max 100
  characters). There are no first-name or last-name fields.
- The SCIM API (`/scim/v2/Users`) supports `displayName` only. PagerDuty
  doesn't list the standard SCIM `name.givenName` and `name.familyName` fields
  as supported.
- **Unverified:** whether the live SCIM endpoint returns a `name` object
  anyway. One probe call will settle this.

## Contact methods

- `GET /users?include[]=contact_methods` returns full contact-method records
  inline. Without it, the list only contains references (id, type, summary).
- The types include `email_contact_method`, `phone_contact_method`,
  `sms_contact_method` and `push_notification_contact_method`.
- Each record has a `label` (such as "Work" or "Mobile") and an `address`.
  Phone and SMS records also carry a separate `country_code`.
  **Confirmed (live probe, 2026-12-28):** it is an integer (for example `1`).
- Other `include[]` values on `/users`: `notification_rules`, `teams`,
  `subdomains`, and, on the single-user endpoint only, `calendar_urls`. That
  include doesn't add a `calendar_urls` object. It adds two top-level user
  fields, `http_cal_url` and `web_cal_url` (per the Get User reference page).
  PD also returns them unasked when the key belongs to the user being fetched.
  Don't request or print them: those URLs work as credentials.

## Request basics

- Base URL: `https://api.pagerduty.com`
- Headers: `Authorization: Token token=<key>`,
  `Accept: application/vnd.pagerduty+json;version=2`

## Live probe results (2026-12-28)

One call: `GET /users?limit=2&include[]=contact_methods&total=true` against
the test account.

- **Rate-limit headers come back on normal 200 responses:**
  `ratelimit-limit: 960`, `ratelimit-remaining: 956`, `ratelimit-reset: 54`.
  A client can read how much quota is left without waiting for a 429.
- **`x-request-id` is present.** Include it in error messages.
- **The account has 49 users** (`total: 49`). With the default page size of
  100 there is only one page, so the paging test needs `--page-size`.
- **`include[]=contact_methods` returns full contact methods inline in the
  list call**, at no extra cost. Each record has `id`, `type`, `summary`,
  `self`, `html_url`, `label`, `address` and `enabled`. Email records add
  `send_short_email` and `send_html_email`. Phone and SMS records add
  `blacklisted` and `country_code`, which is an **integer** (for example
  `1`). There is no need for a separate call per contact method.
- **User record keys seen:** `avatar_url`, `billed`, `color`,
  `contact_methods`, `coordinated_incidents`, `created_via_sso`,
  `description`, `email`, `html_url`, `id`, `invitation_sent`, `job_title`,
  `locale`, `name`, `notification_rules`, `role`, `self`, `summary`, `teams`,
  `time_zone`, `type`. Note that `billed`, `locale` and
  `coordinated_incidents` aren't in the field list given in the docs.
  `notification_rules` and `teams` appear as references (not requested in
  `include[]`).

## Live probe results, round 2 (2026-12-28)

- **Confirmed:** `GET /users/{id}?include[]=contact_methods&include[]=notification_rules&include[]=teams`
  returns full records. Without the includes, the same fields come back as
  references: `team_reference`, `assignment_notification_rule_reference`,
  `email_contact_method_reference`.
- Notification rules have `urgency`, `start_delay_in_minutes` and a nested
  `contact_method`.
- Teams have `name`, `description`, `default_role` and `parent`.
- **Unknown or malformed user ID:** 404, `{"error":{"message":"Not Found","code":2100}}`.
- **Empty user ID:** `GET /users/` returns **200 with the user list**. The
  client must reject empty IDs itself.
- **Teams:** the account has 2. `GET /users?team_ids[]=<id>` works (13
  members on one team).
- **Unknown team ID in `team_ids[]`:** 200 with an empty `users` array, not
  an error.
- **`GET /teams/<unknown>`:** 404, `{"error":{"code":6001,"message":"Team Not Found"}}`.
