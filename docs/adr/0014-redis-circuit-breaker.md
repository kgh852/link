# 0014 Circuit breaker in front of Redis

Status: accepted with criterion 2 missed once (see Measured). Criteria were written and merged
before measuring.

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

## Decision

- A go-redis hook on the shared client, so the cache, rate limits and sessions all skip Redis
  together. Three consecutive unreachable errors open it for 5 s; then one request probes.
  Redis replies (`redis.Nil`, `WRONGTYPE`) and cancelled requests are not failures.
- The probe's context is marked so the connection setup it triggers (HELLO, SELECT, which
  go-redis runs through the same hooks) is not refused as a second request.
- Skipped calls return `ErrCircuitOpen`, so callers keep their existing fallbacks: Postgres
  for links, process memory for limits, `503` for admin sessions. They still count in
  `link_dependency_errors_total{dependency="redis"}`; opening and closing are logged.
- Handlers pass the resolved link to the sharing service, so a gallery, download, thumbnail
  or zip resolves its link once instead of twice.

## Measured

2026-12-23, compose on the dev PC, gallery `/trip`, 20 timed requests per run over
`127.0.0.1`. Each script invocation does two runs per state.

| | Redis up | Redis stopped | Recovery |
|---|---|---|---|
| Baseline (main b8cc452), invocation 1 | 3, 3 ms | 1035, 119 ms | 4.2 s |
| Baseline, invocation 2 | 4, 4 ms | 1033, 109 ms | 4.4 s |
| First implementation, invocations 1-2 | 4, 4 / 3, 3 ms | 3, 6 / 5, 3 ms | not recovered after 30 s |
| Change, invocation 1 | **6**, 3 ms | 4, 3 ms | 4.4 s |
| Change, invocation 2 | 3, 3 ms | 2, 2 ms | 4.8 s |

Not in the criteria, measured for the hung-Redis case (`docker compose pause redis`: the
connection opens, nothing answers): baseline 2207 and 2218 ms, change 2 and 2 ms.

| Criterion | Result |
|---|---|
| 1. Stopped, median at most 300 ms | Met: 2-5 ms |
| 2. Up, at most 10% above baseline | Missed in one of four runs: 6 ms against 3-4 ms |
| 3. Recovery within 10 s | Met after the fix: 4.4 and 4.8 s |
| 4. Limits in memory, admin `503` while open | Met: tests |

Notes:

- The first runs used `localhost`; on Windows Python tried `::1` first and every request
  took about 2 s more. Rerun over `127.0.0.1`. The 225 ms in 0010 is not comparable.
- "Stopped" in compose is a DNS failure: the name `redis` stops resolving. The first run
  after stopping hits resolver timeouts (about 1 s per page), later runs fail fast. In
  Kubernetes the Service name keeps resolving, so a dead pod shows up as a refused or hung
  connection; the pause case above is the hung one.
- Criterion 2 was written expecting a median near 225 ms, where 10% is 22 ms. At 3 ms it is
  0.3 ms, below what this setup resolves. Recorded as missed, not changed. The hook adds a
  mutex per Redis call; nothing in it accounts for 3 ms.
- The first implementation never recovered: its probes opened a connection whose setup
  commands went through the breaker and were refused as concurrent calls. Found by
  criterion 3, reproduced with a TCP proxy test, fixed by marking the probe's context.

## Costs

- A burst of up to three slow requests opens the circuit; until then each pays its timeout.
- While open, Redis is skipped for up to 5 s after it recovers.
- Per pod: each replica opens and probes on its own.

## Revisit when

- Redis replies slowly instead of failing, so calls succeed late: count slow calls too.
- Criteria for later experiments: state latency thresholds in absolute terms when the
  baseline is a few milliseconds.
