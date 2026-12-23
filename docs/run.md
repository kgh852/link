# Run

## Image

`ghcr.io/kgh852/link`, built for linux/amd64 and linux/arm64.

| Tag | Pushed when |
|---|---|
| `X.Y.Z`, `X.Y`, `latest` | A `vX.Y.Z` tag is pushed |
| `edge`, `sha-<7>` | A commit lands on `main` |

Deploy a semver tag. `edge` and `sha-*` exist for testing a commit before release.
Every image carries a provenance attestation and an SBOM.

## Runtime contract

- Base image `gcr.io/distroless/static-debian12:nonroot`, user `65532:65532`.
- Works on a read-only root filesystem. It writes nothing to disk.
- `ENTRYPOINT ["/link"]`, no arguments. Configuration is env only, see [config.md](config.md).
- Ports: `8080` app, `9090` metrics.
- Probes: liveness `/healthz`, readiness `/readyz` on 8080. `/readyz` fails while Postgres
  does not answer a ping, so a pod that lost its database stops receiving traffic. Redis is
  not part of readiness ([adr/0005](adr/0005-redis-is-a-cache.md)).

## Memory

Measured on the local image, heap sampled from `/metrics` every 0.1 s, two runs each:

| Load | Peak heap | Peak RSS |
|---|---|---|
| Idle | 4 MiB | 18 MiB |
| One 300 MiB non-image upload | 74 MiB | 160 MiB |
| Zip download of a 300 MiB bundle (3 files) | 5 MiB | 28 MiB |
| One 24 MP JPEG (9 MB) with thumbnail | 98 MiB | |
| One 25 MP PNG (27 MB) with thumbnail | 206 MiB | |
| Three 25 MP PNGs at once, default GC | 422-463 MiB | |
| Three 25 MP PNGs at once, `GOMEMLIMIT=300MiB` | 275 MiB | 317 MiB |

Without the one-thumbnail-at-a-time slot, three PNGs at once peaked at 547-612 MiB.

For lab: memory limit `384Mi`, request `128Mi`, and env `GOMEMLIMIT=300MiB` (about 80% of
the limit) so the garbage collector works harder before the kernel would kill the pod.
`GOMEMLIMIT` is read by the Go runtime, not by config, so it is not a `LINK_` variable.

## Startup

1. Read and validate every variable. Any problem: print the full list, exit 1.
2. Open a fixed-size Postgres pool (4 connections unless `pool_max_conns` is in the URL)
   and ping it. Unreachable within 30 seconds: exit 1 and let Kubernetes restart the pod.
3. With `LINK_MIGRATE_ON_START=true`, apply pending migrations under a Postgres advisory
   lock, so replicas starting together apply each migration once.
4. Connect to Redis. If it does not answer, log a warning and continue; lookups go to Postgres.
5. Start listening.

A fixed-size pool (min = max) opens every connection at startup instead of in a burst under
the first traffic spike.

### Migrations during a rolling update

Old and new pods share the schema while a rollout runs. Every migration must work with the
previous release's code:

- Add columns as nullable or with a default; never rename or drop in the same release.
- Remove a column only after a release that no longer reads it is fully rolled out.
- Never edit an applied migration file; add a new one.

## Shutdown

On `SIGTERM` or `SIGINT`:

1. `/readyz` starts returning `503`.
2. The process keeps serving for `LINK_SHUTDOWN_DRAIN_DELAY` (default 5s) while the gateway
   removes the pod from its endpoints. Closing listeners at once would refuse requests that
   are already on their way.
3. Listeners close. In-flight requests get up to 25 seconds to finish.
4. The click buffer is flushed to Postgres.
5. The process exits with status 0, or 1 if a server failed.

Set `terminationGracePeriodSeconds` to at least drain delay + 25s + margin, for example 35.
The delay lives in the app because the distroless image has no `sleep` for a `preStop` hook.

## HTTP hardening

| Setting | Value | Why |
|---|---|---|
| `ReadHeaderTimeout` | 10s | Slow-header clients cannot hold connections open |
| `IdleTimeout` | 120s | Idle keep-alive connections are reclaimed |
| `ReadTimeout`, `WriteTimeout` | none | 1 GiB uploads and zip streams outlive any fixed timeout; body size is capped per route instead |

Every response carries:

| Header | Value |
|---|---|
| `Content-Security-Policy` | `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' <storage origin>; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'` |
| `Referrer-Policy` | `no-referrer`, so link codes never leak to sites a recipient opens next |
| `X-Content-Type-Options` | `nosniff` |
| `X-Frame-Options` | `DENY` |
| `Strict-Transport-Security` | `max-age=31536000`, only when `LINK_BASE_URL` is https |

The storage origin is in `img-src` because thumbnails redirect to presigned URLs and CSP
applies to the redirect target.

A panic in a handler returns `500`, is logged with the request ID, and is counted in metrics.

## Metrics

| Name | Type | Labels |
|---|---|---|
| `link_http_requests_total` | counter | `route`, `method`, `code` |
| `link_http_request_duration_seconds` | histogram | `route` |
| `link_redirects_total` | counter | `kind`: `url` redirects, `bundle` gallery views (not password forms) |
| `link_downloads_total` | counter | `type` (`file`, `zip`) |
| `link_rate_limited_total` | counter | `scope` (`page`, `thumbnail`, `unlock`) |
| `link_upload_bytes_total` | counter | Bytes of files stored and recorded; rejected or rolled-back uploads are not counted. Uploads stream through the pod, so a memory or network rise during uploads shows here |
| `link_clicks_dropped_total` | counter | |
| `link_dependency_errors_total` | counter | `dependency` (`postgres`, `redis`, `s3`, later `oidc`) |
| `link_build_info` | gauge | `version` |

`route` is the router pattern such as `/{code}`, never the requested path, so series count
stays fixed no matter how many links exist. Requests that match no route share `route="unmatched"`.
Go runtime and process metrics (`go_*`, `process_*`) are exported as well.

With no log collection in lab, `link_dependency_errors_total` is what ties a rise in `5xx`
to its cause after the pod's logs are gone. See [adr/0004](adr/0004-metrics-without-log-collection.md).

## Logs

One JSON line per event on stdout. Request lines carry `route`, `method`, `status`,
`duration_ms` and `request_id`. Server errors log at `error`, probe requests at `debug`,
everything else at `info`. Secrets and client IPs are never logged.

## Wiring in lab

| Piece | What to set |
|---|---|
| Metrics | `ServiceMonitor` on the Service port `9090` (kube-prometheus-stack) |
| Alerts | `PrometheusRule`, routed by Alertmanager to Discord |
| Logs | Not collected. Read with `kubectl logs` while the pod exists. |
| Grafana, link stats | PostgreSQL data source with a read-only role on `clicks` and `links` |
| Authentik | OAuth2/OpenID provider `link`, confidential, redirect URI `https://go.rlarngus.club/auth/callback`, RS256 signing key, scopes `openid profile`, "Include claims in id_token" on (the app reads `groups` and `preferred_username` from the ID token only). Admin users in `LINK_ADMIN_GROUP`. |
| Ingress | Istio Gateway with an `HTTPRoute` for `go.rlarngus.club` to Service port `8080` |
| Client IP | The Gateway Service needs `externalTrafficPolicy: Local` (set through the Gateway's `infrastructure`). With `Cluster` the request passes the k3s svclb pod, whose pod-CIDR address is trusted, so the app sees Cloudflare's edge or a forged `X-Forwarded-For` as the client. `LINK_TRUSTED_PROXIES` holds the pod CIDR and Cloudflare's ranges, read right to left, so a visitor's own `X-Forwarded-For` entries are never used. Allowing 80/443 on the origin only from Cloudflare closes direct access as well. |
| Upload size | Cloudflare's Free plan rejects request bodies over 100 MB with `413` before they reach the app. While the host is proxied, `LINK_MAX_FILE_SIZE` must stay below that; downloads are not affected because they redirect to storage. |

Starting alerts:

| Alert | Expression | For |
|---|---|---|
| High 5xx ratio | `sum(rate(link_http_requests_total{code=~"5.."}[5m])) / sum(rate(link_http_requests_total[5m])) > 0.01` | 5m |
| Target down | `up{job=~".*link.*"} == 0` | 2m |
| Dependency failing | `sum by (dependency) (rate(link_dependency_errors_total[5m])) > 0` | 5m |

## Release

```sh
git switch main && git pull
git tag v0.1.0
git push origin v0.1.0
```

CI tests the tag, pushes the image, and creates a GitHub release with generated notes.
The lab Image Updater picks up the new semver tag. See [adr/0003](adr/0003-release-by-tag.md).
