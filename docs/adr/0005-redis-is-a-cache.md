# 0005 Redis is a cache, not a dependency

## Context

Every replica uses the same Redis for the code lookup cache. The original design listed
Redis in `/readyz` next to Postgres. Links are stored in Postgres; Redis only holds copies.

## Options

| Option | For | Against |
|---|---|---|
| Redis in `/readyz`, fail requests when it is down | Simple mental model | One Redis outage marks every pod unready at once: a full outage caused by a cache |
| Redis outside `/readyz`, fall back to Postgres | Redirects keep working; only latency and DB load rise | Postgres takes every lookup while Redis is down |

## Decision

Redis is optional at runtime.

- Startup does not fail when Redis is unreachable; it logs a warning.
- A failed cache read or write falls through to Postgres and increments
  `link_dependency_errors_total{dependency="redis"}`.
- Client timeouts are short so a dead Redis costs little per request: 250 ms dial and I/O,
  one dial attempt (`DialerRetries`), one command retry. Measured against an unroutable
  address: 0.29 s per lookup, down from 1.73 s with go-redis defaults.
- Any change to a link deletes its cache entry, so edits do not wait for `LINK_CACHE_TTL`.

## Costs

- During a Redis outage each redirect waits up to about 0.3 s for the failed cache call
  before reading Postgres. Since 0014 only the calls before the circuit opens pay it.
- Postgres load rises to one query per redirect. At current traffic that is negligible.
- Features that need Redis for correctness must decide their own failure mode when they
  are added. Rate limits: [0010](0010-rate-limit-in-redis-with-memory-fallback.md).
  Admin sessions: [0011](0011-oidc-login-with-redis-sessions.md).

## Revisit when

- Done in [0014](0014-redis-circuit-breaker.md): a circuit breaker skips Redis after
  repeated failures.
- Traffic grows so that Postgres cannot absorb every lookup.
