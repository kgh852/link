# link

Personal URL shortener and file-bundle sharing at go.rlarngus.club. Single Go binary;
Postgres, Redis, S3-compatible storage (OCI); admin login via Authentik OIDC.
Kubernetes manifests, Vault and buckets live in the lab repo, not here.

This runs in production for real recipients on the public internet. Defaults are
production values; anything relaxed for local use must be opt-in and refused outside localhost.

## Commands

    cp .env.example .env && docker compose up --build   # local stack on :8080
    go test -race ./...              # needs LINK_TEST_DATABASE_URL, _REDIS_URL, _S3_ENDPOINT
    golangci-lint run                # includes go vet

## Layout

- cmd/link: wiring only.
- internal/<pkg>: one concern per package. Handlers call links/stats, never store directly.
- migrations/: goose SQL, embedded. Never edit an applied migration; add a new one.
  Old and new pods share the schema during a rollout: expand first, contract a release later.
- internal/store/storetest: per-test throwaway databases. Use it instead of the shared DB.
- web/: templates and static files, embedded.
- docs/: how it works and how to run it. docs/adr/ holds decisions.

## Rules

- Config is env only (LINK_*). A new variable goes into internal/config, .env.example
  and docs/config.md in the same change; a test enforces it.
- Never log secrets. Never store raw client IPs.
- Metric `route` labels use the chi pattern, never the raw path.
- Test first. Store tests hit real Postgres; S3 is mocked behind its interface.
- No comments in code, YAML or SQL. Names and small functions carry the meaning.
- Clean code: short functions, one level of abstraction each, errors wrapped with context,
  no package-level mutable state, dependencies passed in through constructors.
- A behavior change updates its docs/ page in the same PR. A new choice gets an ADR.

## Git

- `feat|fix|chore: summary`, no scope, `!` for breaking.
- Author kgh852 <162582453+kgh852@users.noreply.github.com>. No Co-Authored-By trailers.
- One topic per PR. Body: Problem / Cause / Fix / Verification.
- Release: push tag vX.Y.Z on main. lab Image Updater follows the semver image tag.

## Notes

Non-obvious findings. Add one line when something surprises you; delete it when it stops being true.

- OCI Object Storage S3 API needs path-style addressing and has no usable bucket CORS,
  so uploads stream through the app (docs/adr/0001).
- Anything created with GITHUB_TOKEN (PRs, tags, releases) does not trigger other
  workflows. That is why releases are manual tags (docs/adr/0003).
- prometheus/client_golang 1.25 needs Go 1.26+, so go.mod pins 1.27.5. An older local Go
  downloads 1.27.5 into the module cache on first use (GOTOOLCHAIN=auto).
- `-race` needs cgo; on Windows without a C compiler it only runs in CI.
- OIDC issuers are compared as exact strings. Never trim the trailing slash of LINK_OIDC_ISSUER.
- go-redis v9 dials up to 5 times per connection by default (DialerRetries), separate from
  MaxRetries, and MaxRetries 0 means 3. A dead Redis cost 1.7s per request until both were set.
- MinIO stopped publishing community images in Oct 2025; local and CI S3 is SeaweedFS (docs/adr/0006).
  It reserves 7 volumes per bucket and defaults to 10 volumes: run it with
  `-volume.max=100 -master.volumeSizeLimitMB=64` and never create a bucket per test.
- curl in Git Bash on Windows sends non-ASCII arguments in CP949, so Korean file names
  arrive broken. Test them from Go or Python, which send UTF-8.
- go-oidc v3.22 keeps the JWKS fetch context with `context.WithoutCancel`, so discovery can run
  on a request context. Older guides that say to use `context.Background()` predate that.
- go-redis runs a new connection's setup (HELLO, SELECT) through the client's hooks with the
  caller's context. A hook that refuses calls must let those through (docs/adr/0014).
- Time local HTTP against 127.0.0.1, not localhost: Windows clients try ::1 first and each
  request lost about 2 s against compose, which listens on IPv4 only.
- Cloudflare caches /static/*.css and .js at the edge even without Cache-Control from the app.
  Link static files through the `asset` template function so each release changes the URL (docs/adr/0015).
- GHCR packages start private. Make the package public after the first push or the
  cluster needs a pull secret.
