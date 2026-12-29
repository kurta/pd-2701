# Rate limiting and retries: `pdab` vs `go-pagerduty`

Date: 2026-12-29

**`pdab`'s retry logic is safer for this tool, and hand-writing the client was
a sound choice.** The library retries nothing by default, and its opt-in retry
loop has several bugs. Neither client paces itself to avoid 429s; both only
react to them.

## What was compared

- **`pdab`:** `internal/pd/transport.go` and `internal/pd/client.go` at
  `e80e30e`.
- **`go-pagerduty`:** `client.go` at `e4de2e3`, 54 commits past v1.8.0. Line
  numbers below refer to that commit.
- **Method:** both retry paths were read in full. The library was also run
  against a local fake server to confirm the problems marked "reproduced".
  Nothing was sent to PagerDuty. The probe code was temporary and isn't in
  this repo.

## Side by side

| | `pdab` | `go-pagerduty` |
| :-- | :-- | :-- |
| **On by default** | Yes, 5 attempts in total | No, `MaxRetries: 0`; opt in with `WithRetryPolicy`, marked "experimental" |
| **Configurable** | No, constants | Yes, retry count and maximum delay |
| **Retried statuses** | 429, 502, 503, 504 | 429 and all 5xx, including 500 |
| **Network errors** | Retried, including failures while reading the body | Retried, but not failures while reading a 2xx body |
| **429 wait** | `ratelimit-reset`, then `Retry-After`, then back-off; headers clamped to 1–60 s | `ratelimit-reset` with no limits, then back-off |
| **Back-off** | 1, 2, 4, 8 s | 1, 2, 4… s, up to the maximum delay |
| **Jitter** | 0–500 ms on every wait | None, though the comment says "with jitter" |
| **Time limits** | 10 s per attempt, about 2 min per request | No overall limit; relies on the caller's context |
| **After giving up** | Circuit breaker stops the rest of the run | Each call starts again from scratch |
| **Visibility** | Logs each wait; the error gives attempts and time waited; `--stats` | Silent; returns only the last error |
| **Cancelling a wait** | Yes | Yes |
| **Concurrent use** | No, serial by design | No built-in throttling or shared 429 state |

## Problems in the library

1. **Retried writes send an empty body** (reproduced; `client.go:642-649`).
   Every attempt shares one body reader, and the first attempt uses it up.
   `CreateTeam` sent its JSON, got a 503, then retried with an empty body. The
   existing test, `TestClient_RetriesHandleRequestBodies`, misses this because
   it never checks the body.
2. **`ratelimit-reset` isn't bounded** (reproduced; `client.go:731-733`). With
   a 1 s maximum delay, a reset of 4 still waited 4 s. Values of `0` and `-5`
   each caused five back-to-back requests with no wait.
3. **`NewOAuthClient` ignores its options** (reproduced; `client.go:350-352`),
   so `WithRetryPolicy` does nothing there.
4. **Failed responses aren't closed before a retry** (reproduced;
   `client.go:649-659`), so each retry opened a new connection.
5. **Network errors lose their cause** (reproduced; `client.go:713`). They are
   wrapped with `%v`, so `errors.Is(err, context.DeadlineExceeded)` returns
   false.
6. **Retries aren't in v1.8.0** (from the tags and history), the newest tag in
   the clone. Using them means pinning a commit from main.
7. **Non-idempotent POSTs are retried** after network errors and 5xx
   (reproduced for a 503; `client.go:727`). This risks duplicates if the first
   request succeeded. For now, problem 1 partly masks this.

`pdab` only sends GETs, so problems 1 and 7 wouldn't affect it. It uses an API
token rather than OAuth, so 3 wouldn't either. Problems 2, 4, 5 and 6 would.

## Where the library does better

- **Flexibility:** callers can tune the policy and supply their own HTTP
  client.
- **Retrying 500s:** this can help with brief faults. `pdab` deliberately
  doesn't, so a single 500 ends a `list` run.
- **Error helpers:** `RateLimited()` and `Temporary()` are handy for callers
  who write their own retry loop.

## Small gaps in `pdab`

- **The 2-minute limit is slightly soft.** It is checked before each wait, not
  during the next attempt, so a request can take about 2 min 10 s. The README
  says 2 minutes.
- **The breaker is strict.** One request that runs out of retries ends the
  whole run, even if the fault was specific to that ID. This is documented and
  reasonable for a short CLI run.
- **`Retry-After` dates aren't parsed**, only whole seconds. The impact is low
  because PagerDuty doesn't document that header.

## Recommendations

1. **Keep the hand-written client.** The README's current reason is that retry
   behavior "should be visible and tested". A stronger one is that the
   library's retries are off by default and unreleased, and its reset waits
   are unbounded.
2. **Consider retrying 500s**, perhaps just once. All of `pdab`'s requests are
   GETs, so repeating them is safe.
3. **Fix the 2-minute wording**, or enforce the limit with a context deadline.
4. **Leave pacing on `ratelimit-remaining` as future work.** Serial requests
   rarely approach 960 per minute.
