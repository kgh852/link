# 0014 Circuit breaker in front of Redis

Status: proposed. Criteria below were written and merged before measuring.

## Context

Redis holds the link cache (0005), rate limit counters (0010) and admin sessions (0011).
During an outage every call waits for its 250 ms timeout before falling back. A gallery
request makes five such calls: one rate limit increment, then two link resolves (handler and
sharing service), each a cache read and a cache write. Measured in 0010: median 1253-1515 ms
with Redis stopped against 225-228 ms with Redis up.

## Criteria

Setup: local compose from the commit under test, demo bundle `/trip`, sequential requests
from Python on the same PC. Local latency is usually not trusted here; it is used because
the effect is whole 250 ms timeouts, several times larger than run-to-run noise.

Per run: 3 warm-up requests, then 20 timed requests; median and max. Two runs per state,
baseline and change on the same day.

| State | How |
|---|---|
| Redis up | Normal compose |
| Redis stopped | `docker compose stop redis`, wait 5 s, then warm-up |
| Recovery | `docker compose start redis` during the stopped state |

Adopted when all hold in both runs:

1. Redis stopped: gallery median at most 300 ms.
2. Redis up: gallery median no more than 10% above the same-day baseline median.
3. Recovery: within 10 s of Redis starting, `link_dependency_errors_total{dependency="redis"}`
   stops increasing and a resolve is served from the cache again.
4. Behaviour tests: rate limits still count in memory, admin pages still answer `503` while
   the breaker is open.

A criterion that is missed is recorded as missed, not adjusted.

## Measured

Pending.
