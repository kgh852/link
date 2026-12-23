# Config

All configuration comes from environment variables. The process reads every variable at
startup. If any required value is missing or malformed, it prints the full list of problems
and exits with status 1.

Sizes accept `KiB`, `MiB` and `GiB`. Durations use Go syntax (`90s`, `10m`, `168h`).
Secret values are printed as `***` in the startup log.

`.env.example` lists every variable; the compose stack reads it as `.env`. A test fails when
config reads a variable missing from `.env.example` or this page, or when either lists one
config does not read. The example `LINK_SESSION_SECRET` is refused unless `LINK_BASE_URL`
is `http://localhost`.

## Required

| Variable | Secret | Example | Used for |
|---|---|---|---|
| `LINK_BASE_URL` | | `https://go.rlarngus.club` | Short links and the OIDC redirect URL |
| `LINK_DATABASE_URL` | yes | `postgres://link:***@host:5432/link?sslmode=disable` | Pool is fixed at 4 connections; add `pool_max_conns=N` to change it. Keep replicas × N under the server's `max_connections`. |
| `LINK_REDIS_URL` | yes | `redis://:***@host:6379/1` | Use a DB number no other app uses. Redis being down does not stop startup or redirects, see [adr/0005](adr/0005-redis-is-a-cache.md). |
| `LINK_S3_ENDPOINT` | | `https://<ns>.compat.objectstorage.ap-tokyo-1.oraclecloud.com` | `http://s3:8333` in compose. Used by the app only; browsers get `LINK_S3_PUBLIC_ENDPOINT`. |
| `LINK_S3_REGION` | | `ap-tokyo-1` | |
| `LINK_S3_BUCKET` | | `link` | |
| `LINK_S3_ACCESS_KEY` | yes | | |
| `LINK_S3_SECRET_KEY` | yes | | |
| `LINK_OIDC_ISSUER` | | `https://auth.rlarngus.club/application/o/link/` | Endpoints come from discovery. Kept exactly as given, trailing slash included. |
| `LINK_OIDC_CLIENT_ID` | | `link` | |
| `LINK_OIDC_CLIENT_SECRET` | yes | | |
| `LINK_SESSION_SECRET` | yes | 32+ random bytes, base64 | Session and unlock cookies, visitor hash salt |

## Optional

| Variable | Default | Notes |
|---|---|---|
| `LINK_HTTP_ADDR` | `:8080` | |
| `LINK_METRICS_ADDR` | `:9090` | Empty disables the metrics server |
| `LINK_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `LINK_LOG_FORMAT` | `json` | `json`, `text` |
| `LINK_ADMIN_GROUP` | `lab-admins` | Required value in the ID token `groups` claim |
| `LINK_S3_FORCE_PATH_STYLE` | `true` | OCI needs `true` |
| `LINK_S3_PUBLIC_ENDPOINT` | `LINK_S3_ENDPOINT` | Host put into presigned download URLs and the CSP `img-src`, i.e. the address browsers use. Only differs locally, where the app reaches `http://s3:8333` and the browser `http://localhost:8333`. Leave empty on OCI. |
| `LINK_PRESIGN_TTL` | `10m` | Lifetime of download URLs |
| `LINK_UPLOAD_PART_SIZE` | `16MiB` | 5MiB to 5GiB (S3 part limits), checked at startup. Upload memory grows with part size × concurrency; measured about 74 MiB heap at the defaults ([adr/0001](adr/0001-upload-through-app.md#measured)) |
| `LINK_UPLOAD_CONCURRENCY` | `2` | |
| `LINK_MAX_FILE_SIZE` | `1GiB` | |
| `LINK_MAX_BUNDLE_FILES` | `50` | |
| `LINK_DEFAULT_BUNDLE_EXPIRY` | `168h` | `0` means no expiry |
| `LINK_CLEANUP_INTERVAL` | `1h` | |
| `LINK_RETENTION_AFTER_EXPIRY` | `24h` | Grace period before expired bundles are deleted |
| `LINK_CACHE_TTL` | `10m` | Redis cache for code lookups |
| `LINK_SHUTDOWN_DRAIN_DELAY` | `5s` | Time between failing `/readyz` and closing listeners on `SIGTERM`. `0s` locally. |
| `LINK_RATE_LIMIT` | `60/m` | Per client IP on public routes. Unlock is fixed at `5/m`. |
| `LINK_TRUSTED_PROXIES` | `10.42.0.0/16` | CIDRs whose `X-Forwarded-For` is trusted |
| `LINK_COUNTRY_HEADER` | empty | For example `CF-IPCountry` |
| `LINK_HOME_URL` | empty | Where `/` redirects, for example `https://www.rlarngus.club`. Empty: `/` is `404`. |
| `LINK_MIGRATE_ON_START` | `true` | Applies pending migrations before serving, under an advisory lock |
| `LINK_DEV_ADMIN_BYPASS` | `false` | Skips admin login. Startup fails unless `LINK_BASE_URL` starts with `http://localhost`. |

## Where values come from in lab

Secrets come from Vault into one Secret read with `envFrom`; the Vault paths are defined in
the lab repo, not here.

| Variable | Source |
|---|---|
| `LINK_DATABASE_URL` | CNPG role and database `link` |
| `LINK_REDIS_URL` | Shared Redis, its own DB number |
| `LINK_S3_*` | OCI bucket `link` and a Customer Secret Key |
| `LINK_OIDC_*` | Authentik provider `link` |
| `LINK_SESSION_SECRET` | Generated once, 32+ random bytes |
| `LINK_TRUSTED_PROXIES` | Pod CIDR `10.42.0.0/16` plus Cloudflare's ranges (cloudflare.com/ips) |
| `LINK_COUNTRY_HEADER` | `CF-IPCountry` |
| `LINK_MAX_FILE_SIZE` | `90MiB` (94.4 MB), under Cloudflare's 100 MB body limit, see [ADR 0013](adr/0013-upload-limit-under-cloudflare.md) |
