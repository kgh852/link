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

On `SIGTERM`:

1. `/readyz` starts returning `503` so the load balancer stops sending traffic.
2. In-flight requests get up to 25 seconds to finish.
3. The click buffer is flushed to Postgres.
4. The process exits.

Set `terminationGracePeriodSeconds` above 25, for example 30.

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
stays fixed no matter how many links exist.

## Logs

One JSON line per event on stdout. Request lines carry `route`, `status`, `duration`
and `request_id`. Secrets and client IPs are never logged.

## Release

```sh
git switch main && git pull
git tag v0.1.0
git push origin v0.1.0
```

CI tests the tag, pushes the image, and creates a GitHub release with generated notes.
The lab Image Updater picks up the new semver tag. See [adr/0003](adr/0003-release-by-tag.md).
