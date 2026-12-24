# Overview

link turns a long URL or a set of files into one short link on `go.rlarngus.club`.
Only the admin creates links. Anyone who has a link opens it without signing in.

| Page | Covers |
|---|---|
| [sharing.md](sharing.md) | Short links, bundles, codes, passwords, expiry |
| [stats.md](stats.md) | What a visit records and what it never records |
| [http.md](http.md) | Every route and its status codes |
| [config.md](config.md) | All `LINK_*` environment variables |
| [run.md](run.md) | Image, probes, shutdown, metrics, releases |
| [develop.md](develop.md) | Local stack, tests, checks before a PR |
| [adr/](adr/) | Decisions and the reasons behind them |

## Components

```mermaid
flowchart LR
  visitor["Visitor"] --> app["link :8080"]
  admin["Admin"] --> app
  app <--> authentik["Authentik OIDC"]
  app <--> redis[(Redis)]
  app <--> pg[(Postgres)]
  app -- "upload, zip read" --> s3[(Object storage)]
  visitor -- "presigned GET" --> s3
  prom["Prometheus"] --> metrics["link :9090/metrics"]
```

| Part | Holds | Lost if it goes away |
|---|---|---|
| Postgres | `links`, `files`, `clicks` | Everything except file bytes |
| Redis | Code lookup cache, rate-limit counters, sessions | Admin sessions and rate-limit state; links still resolve from Postgres |
| Object storage | File bytes and thumbnails | File contents |

## Request paths

- **URL link**: `/{code}` → Redis cache, then Postgres on a miss → `302` to the target.
- **Bundle page**: `/{code}` → photo album: a banner, 3:4 thumbnail tiles that open the
  original at `/{code}/i/{fileID}`, other files listed below.
- **File download**: `/{code}/f/{fileID}` → checks and counts the download → `302` to a
  presigned GET URL. The file bytes never pass through the app.
- **Zip**: `/{code}/zip` → the app reads each object and streams a stored (uncompressed)
  zip. No temporary files.
- **Upload**: admin browser → app → multipart upload to object storage. Memory use is
  fixed regardless of file size: 16 MiB parts, 2 in flight, about 74 MiB of heap measured
  ([adr/0001](adr/0001-upload-through-app.md#measured)).

## Data model

```sql
links  (id, code UNIQUE, kind url|bundle, target_url, title, password_hash,
        expires_at, max_downloads, download_count, disabled, created_at, updated_at)
files  (id uuid, link_id → links ON DELETE CASCADE, object_key, thumb_key, name,
        size, content_type, width, height, position, created_at)
clicks (id, link_id → links ON DELETE CASCADE, file_id, action view|redirect|download|zip,
        at, country, browser, os, device, referer_host, visitor_hash)
```

- `kind = 'url'` exactly when `target_url` is set (table check).
- Indexes: `files (link_id, position)`, `clicks (link_id, at)`.
- Migrations live in `migrations/` and run at startup when `LINK_MIGRATE_ON_START=true`.

## Object keys

| Object | Key |
|---|---|
| Original file | `files/{file_uuid}` |
| Thumbnail | `thumbs/{file_uuid}.jpg` |

The original file name is not part of the key. Downloads set it through the presigned
`Content-Disposition` header.
