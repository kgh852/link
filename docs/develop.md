# Develop

## Local stack

```sh
cp .env.example .env
docker compose up --build
```

Compose starts Postgres 18, Redis 8, SeaweedFS as the S3 store with a `link` bucket, and
the app. See [adr/0006](adr/0006-seaweedfs-for-local-s3.md) for why not MinIO.
Open <http://localhost:8080/admin>. `LINK_DEV_ADMIN_BYPASS=true` skips the Authentik login
locally and is refused at startup for any non-localhost base URL.

## Commands

| Command | Does |
|---|---|
| `go test -race ./...` | All tests. Integration tests need `LINK_TEST_DATABASE_URL`, `LINK_TEST_REDIS_URL` and `LINK_TEST_S3_ENDPOINT` and skip without them. `-race` needs cgo; drop it on Windows without a C compiler. |
| `go test ./internal/links -run TestCode` | One package, one test |
| `golangci-lint run` | Lint and format check, includes `go vet`. Config in `.golangci.yml`. |
| `govulncheck ./...` | Known vulnerabilities in reachable code |

Without a local golangci-lint, run the same version CI uses:

```sh
docker run --rm -v "$PWD":/src -w /src golangci/golangci-lint:v2.16.0 golangci-lint run
```

Store and startup tests need a Postgres they can create databases in. Each test makes its
own `link_test_*` database and drops it afterwards. Without the compose stack:

```sh
docker run -d --name link-pg-test -e POSTGRES_USER=link -e POSTGRES_PASSWORD=link -p 55432:5432 postgres:18
docker run -d --name link-redis-test -p 56379:6379 redis:8-alpine
docker run -d --name link-s3-test -p 58333:8333 chrislusf/seaweedfs:4.59 server -s3 -volume.max=100 -master.volumeSizeLimitMB=64
export LINK_TEST_DATABASE_URL=postgres://link:link@localhost:55432/link?sslmode=disable
export LINK_TEST_REDIS_URL=redis://localhost:56379/0
export LINK_TEST_S3_ENDPOINT=http://localhost:58333
```

S3 tests share the buckets `link-test` and `link-e2e` and write under random key prefixes.
SeaweedFS reserves 7 volumes per bucket and allows 10 volumes by default, so two buckets
can already exhaust it (CI failed this way). The flags above raise the limit to 100 volumes of 64 MB. SeaweedFS without an identity config accepts any
access key.

With the compose stack running:

```sh
export LINK_TEST_DATABASE_URL=postgres://link:link@localhost:5432/link?sslmode=disable
export LINK_TEST_REDIS_URL=redis://localhost:6379/0
```

## Tests

| Area | Covers | Backing |
|---|---|---|
| config | Missing-variable list, size and duration parsing, dev bypass guard | Pure |
| links | Code generation, reserved words, collisions, access checks, unlock | Pure |
| http | Public status codes, admin `401`/`403`, CSRF | `httptest` |
| store | Migrations and queries | Real Postgres |
| storage | Service logic behind the `Objects` interface | Fake |
| objects | Multipart streaming, abort on failure, delete | Real SeaweedFS |

Write the failing test first. When a test passes on the first run, break the code on
purpose once to confirm the test can fail.

## Before a PR

```sh
golangci-lint run
go test -race -count=1 ./...
docker build .
```

CI runs the same steps plus `govulncheck` and a multi-arch image build.

## Commits and PRs

- `feat: ...`, `fix: ...`, `chore: ...`. No scope. `!` marks a breaking change.
- One topic per PR. Fill in the template: Problem, Cause, Fix, Verification.
- Squash merge once checks pass.
