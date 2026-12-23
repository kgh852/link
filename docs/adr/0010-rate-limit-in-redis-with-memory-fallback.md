# 0010 Rate limit in Redis, with a per-pod fallback

## Context

Public pages, downloads and password forms are on the internet. Unlock attempts must be
slow enough that guessing a bundle password is impractical, and one client must not be
able to tie up downloads. Several pods may serve traffic. Redis is a cache (0005), so a
feature that relies on it has to decide what happens when it is down.

## Options

| Option | For | Against |
|---|---|---|
| Fixed window counter in Redis, per-pod memory when Redis fails | One count across pods; still limits during an outage | Two code paths; during an outage the limit is per pod |
| Memory only, per pod | No Redis call | Limit multiplies by the replica count |
| Redis only, allow everything when it fails | Simplest | Unlimited password guessing during an outage |
| Redis only, refuse everything when it fails | Strict | A cache outage takes the site down |
| Traefik `RateLimit` middleware | No app code | Counts per Traefik replica in memory; the unlock rule would live in lab manifests, untested with the app |
| Sliding window or GCRA (`redis_rate`) | No burst at window edges | More code or a dependency for a limit this coarse |

## Decision

Fixed one-minute windows: `INCR` and `PEXPIRE` in one transaction on
`link:rl:{scope}:{window start}:{visitor}`. The visitor is an HMAC of the IP with the
session secret, so Redis never holds an IP. The expiry is relative so clock skew between
pods and Redis does not matter. When Redis fails, the pod counts in memory with the same
rule and reports `link_dependency_errors_total{dependency="redis"}`; memory entries are
swept once their window ends.

## Measured

Local compose, gallery page, 10 requests per run, two runs each:

| | Redis up | Redis stopped |
|---|---|---|
| Before (main) | median 225-228 ms | median 1253-1515 ms |
| With rate limit | median 225-236 ms | median 1247-1502 ms |

The extra Redis call did not show beyond run-to-run noise. The outage cost was already
there: the gallery resolves its link twice, and each cache miss tries Redis for both read
and write.

## Costs

- A client can make up to twice the limit across a window edge.
- During a Redis outage the limit is per pod, so N pods allow N times the limit.
- Many IPs (a botnet, or IPv6 addresses from one /64) are many clients. A per-code unlock
  limit would cover that; not built.

## Revisit when

- Redis outages are long or frequent: add a circuit breaker so outages stop costing over
  a second per page (applies to the cache as well).
- Password guessing from many addresses shows in `link_rate_limited_total{scope="unlock"}`
  or the logs: add a per-code limit.
