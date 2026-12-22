# 0004 Metrics without log collection

## Context

lab runs kube-prometheus-stack with Alertmanager to Discord and Grafana. It has no log
store. Three comparable homelabs (pmh-only/lab, wlstmd/lab, noeulnight/homelab) also run
metrics only. Loki with a collector would add roughly 300 to 500 MB on a 12 GB single node.

## Options

| Option | For | Against |
|---|---|---|
| Logs only, metrics derived from logs | One signal | Needs a log store lab does not have; logs vanish with the pod |
| Metrics in the app, logs to stdout uncollected | Fits the existing stack; fixed cost per series; `up` works as an alert | Error details are lost once the pod is gone |
| Both, with Loki | Full detail after the fact | Extra memory and one more system to run |

## Decision

The app exposes Prometheus metrics on `:9090` and writes JSON logs to stdout. Nothing
collects the logs.

- Anything needed later goes to Postgres (link stats) or a metric, not a log line.
- Failures of external calls are counted per dependency in `link_dependency_errors_total`,
  so a `5xx` spike can be traced to Postgres, Redis, storage or OIDC without logs.
- Link codes never become metric labels; per-link numbers live in `clicks`.

## Costs

- After a pod restarts, its error messages are gone; only counts remain.
- Grafana shows service health, not individual requests.

## Revisit when

- An incident cannot be explained from metrics and Postgres alone more than once.
- lab gains spare memory for Loki or another log store.
