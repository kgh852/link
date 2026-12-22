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
- Probes: liveness `/healthz`, readiness `/readyz` on 8080.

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
| `link_redirects_total` | counter | `kind` (`url`, `bundle`) |
| `link_downloads_total` | counter | `type` (`file`, `zip`) |
| `link_upload_bytes_total` | counter | |
| `link_clicks_dropped_total` | counter | |
| `link_build_info` | gauge | `version` |

`route` is the router pattern such as `/{code}`, never the requested path, so series count
stays fixed no matter how many links exist. Requests that match no route share `route="unmatched"`.
Go runtime and process metrics (`go_*`, `process_*`) are exported as well.

## Logs

One JSON line per event on stdout. Request lines carry `route`, `method`, `status`,
`duration_ms` and `request_id`. Server errors log at `error`, probe requests at `debug`,
everything else at `info`. Secrets and client IPs are never logged.

## Release

```sh
git switch main && git pull
git tag v0.1.0
git push origin v0.1.0
```

CI tests the tag, pushes the image, and creates a GitHub release with generated notes.
The lab Image Updater picks up the new semver tag. See [adr/0003](adr/0003-release-by-tag.md).
