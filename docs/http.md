# HTTP

## Public

| Method | Path | Result |
|---|---|---|
| GET | `/` | `302` to `LINK_HOME_URL`, or `404` when it is empty |
| GET | `/robots.txt` | `Disallow: /` for every crawler, so shared links stay out of search results |
| GET | `/{code}` | URL link: `302` to target with `Cache-Control: no-store`. Bundle: gallery, or password form if locked |
| POST | `/{code}/unlock` | Right password: sets the unlock cookie, `303` back to `/{code}`. Wrong: `403` with the form again. Body over 4 KiB `413`, malformed `400` |
| GET | `/{code}/f/{fileID}` | Counts a download, `302` to a presigned GET (`attachment`, `no-store`). Locked: `303` to `/{code}` |
| GET | `/static/*` | Stylesheet, embedded in the binary |
| GET | `/{code}/t/{fileID}` | `302` to the thumbnail's presigned GET (`inline`). Not counted as a download. Locked, or no thumbnail: `404` |
| GET | `/{code}/i/{fileID}` | Image address: `302` to the original's presigned GET (`inline`, `no-store`), for opening or embedding one photo. Only files that got a thumbnail (decoded images). Not counted as a download. Locked: `303` to `/{code}` |
| GET | `/{code}/zip` | Streams every file as one zip, counted as one download. Locked: `303` to the gallery. No files: `404` |

Unknown code: `404` page. Disabled, expired or over the download limit: `410` page.
A failed lookup returns `500` without details; the cause is logged. All pages are HTML,
`no-store`, and in Korean, since recipients are. Titles and file names are escaped by
`html/template`. A bundle whose downloads are used up still shows its gallery; only
downloads return `410`. Opening originals through `/{code}/i/{fileID}` is viewing, not
downloading, so a download limit does not cap it.

`no-store` keeps browsers from remembering the redirect, so disabling a link or changing
its target applies to people who opened it before.
See [sharing.md](sharing.md#access-checks) for the order of checks.

Public routes are limited per client IP, counted in Redis so all pods share one count:

| Scope | Routes | Limit |
|---|---|---|
| `page` | `/{code}`, `/{code}/f/{fileID}`, `/{code}/zip` | `LINK_RATE_LIMIT` (default `60/m`) |
| `thumbnail` | `/{code}/t/{fileID}`, `/{code}/i/{fileID}` | 10 × `LINK_RATE_LIMIT`, since one gallery view loads up to 50 |
| `unlock` | `POST /{code}/unlock` | 5 per minute, checked before the password |

Above the limit: `429` page in Korean with `Retry-After` in seconds, and
`link_rate_limited_total{scope}` rises. Unknown codes count too, so codes cannot be guessed
quickly. `/`, `/robots.txt`, `/static/*` and the probes are not limited.
See [adr/0010](adr/0010-rate-limit-in-redis-with-memory-fallback.md).

## Admin

All admin routes need a session. A session is only created for an ID token whose `groups`
claim holds `LINK_ADMIN_GROUP`, so having one means being an admin.

| Case | Result |
|---|---|
| No session cookie, unknown or expired session | API: `401` `{"error":"login required"}`. Pages: `303` to `/auth/login?next=<page>`, back to the same page after login |
| `POST`, `PATCH`, `DELETE` without the session's `X-CSRF-Token` | `403` |
| Redis unreachable | `503`; the session is not treated as gone, so pages do not loop through login |

`GET /api/session` returns `{username, csrf_token}` for the admin page to send back in
`X-CSRF-Token`. The token differs from the session ID, which stays in an `HttpOnly` cookie.

With `LINK_DEV_ADMIN_BYPASS=true` (allowed only for `http://localhost`) every admin route
works without login or CSRF token, `/auth/*` is not mounted, and `/api/session` reports `dev`.

| Method | Path | Result |
|---|---|---|
| GET | `/admin` | `302` to `/admin/shares` |
| GET | `/admin/links?q=&before=` | URL links: paste-and-shorten form, list with status and copy button |
| GET | `/admin/shares?q=&before=` | File shares as folders: dropping files anywhere creates a folder and uploads them; "New folder" sets the title. No password, expiry or download limit is set from the pages; settings only offer to clear ones made earlier or through the API |
| GET | `/admin/links/{id}` | Folder contents (name, size, type, date) or link details; drop files to upload; settings and delete in a dialog |
| GET | `/admin/links/{id}/files/{fileID}/thumbnail` | `302` to a presigned thumbnail URL, `no-store` |
| GET | `/api/links` | List links, with search and paging |
| GET | `/api/links/{id}` | One link, with its files for a bundle |
| POST | `/api/links` | Create a URL link: `{target_url, code?, expires_at?}` |
| POST | `/api/bundles` | Create a bundle: `{title, code?, password?, expires_at?, max_downloads?}` |
| POST | `/api/bundles/{id}/files` | Upload one file (multipart) |
| DELETE | `/api/bundles/{id}/files/{fileID}` | Delete one file |
| PATCH | `/api/links/{id}` | Change expiry, disabled, password or target URL |
| DELETE | `/api/links/{id}` | Delete the link and its objects |
| GET | `/api/links/{id}/stats?range=7d` | Aggregated clicks, see [stats.md](stats.md) (not built yet) |

### Admin pages

Server-rendered with `html/template`; `/static/admin.js` (no build step, no framework) turns
the forms into calls to the JSON API below. The layout is a file manager: a sidebar with
Files and Links, a toolbar with a breadcrumb, and bundles shown as folders. Each section
lists one kind; `kind` in the query is ignored. Dropping files on Files creates a bundle
(title from the first file unless given), then uploads the files one by one; progress shows
in a panel at the bottom right. The CSRF token is in
`<meta name="csrf-token">`, so the page needs no extra request. Pages are `no-store`.
Times are rendered in UTC and shown in the browser's time zone by the script. Uploads go one
file at a time through `XMLHttpRequest` for upload progress, which `fetch` does not report.
See [ADR 0012](adr/0012-server-rendered-admin.md).

### Link API

Every link in a response has this shape. The password hash and object keys never appear.

```json
{"id": 2, "code": "trip", "url": "https://go.rlarngus.club/trip", "kind": "bundle", "title": "Trip",
 "target_url": "", "locked": true, "expires_at": null, "max_downloads": 3, "download_count": 1,
 "disabled": false, "created_at": "...", "updated_at": "..."}
```

`target_url` is present for URL links only.

`GET /api/links?q=&kind=&before=&limit=`

- Newest first. `q` matches code, title or target URL, case-insensitive, as plain text
  (`%` and `_` are not wildcards). `kind` is `url` or `bundle`.
- Paging by cursor: pass the previous response's `next` as `before`. `next` is `null` on the
  last page. `limit` defaults to 50 and is capped at 100. A cursor stays correct while links
  are added, which offset paging does not.
- Each item adds `file_count` and `total_size` in bytes.
- `{"links": [...], "next": "41"}`. Bad `before` or `limit`: `400`.

`GET /api/links/{id}` adds `files`: `{id, name, size, content_type, thumbnail, width, height, position, created_at}`.

`PATCH /api/links/{id}` is a JSON merge patch: fields left out stay, `null` clears.

| Field | Links | `null` |
|---|---|---|
| `title` | both; required for bundles | `400` |
| `expires_at` | both; must be in the future | No expiry |
| `disabled` | both | `400` |
| `password` | bundles | No password. A new password ends every unlock. |
| `max_downloads` | bundles; at least 1 | No limit |
| `target_url` | URL links; absolute http(s) | `400` |

Unknown fields, wrong types and fields for the other kind are `400`; an empty object is
`400`. `200` returns the link. The Redis entry for the code is deleted, so a disabled link
stops resolving at once instead of after `LINK_CACHE_TTL`.

`DELETE /api/links/{id}` deletes the row and its file rows in one transaction, drops the
cache entry, then deletes the objects and thumbnails. An object that fails to delete is
logged and counted as `link_dependency_errors_total{dependency="s3"}`; the link is gone
either way. `204`.

`POST /api/links` takes `{target_url, code?, expires_at?}` and returns `201` with the link.

### Bundle API

`POST /api/bundles` takes `Content-Type: application/json` only (`415` otherwise, which also
stops plain HTML form posts from another site). Unknown fields are `400`, bodies over 64 KiB `413`.

```json
{"title": "Trip", "code": "trip", "password": "...", "expires_at": "2030-01-02T03:04:05Z", "max_downloads": 3}
```

`201` returns the link in the shape above.

`POST /api/bundles/{id}/files` takes `multipart/form-data` with the file in the `file` field.
Other fields are skipped. The part is streamed to object storage as it arrives; nothing is
buffered to memory or disk. `201` returns `{id, name, size, content_type, position, created_at}`.

| Status | When |
|---|---|
| `400` | Not multipart, no `file` field, empty file name, invalid bundle fields |
| `404` | Unknown bundle or file, or the ID is a URL link |
| `409` | Code taken, or the bundle already has `LINK_MAX_BUNDLE_FILES` files |
| `413` | File over `LINK_MAX_FILE_SIZE`, or request body over that plus 1 MiB |
| `500` | Database or storage failure; details are logged, not returned |

## Auth

| Method | Path | Result |
|---|---|---|
| GET | `/auth/login?next=/admin` | Starts Authorization Code + PKCE with fresh state and nonce, `302` to Authentik. `next` must be a local path, otherwise `/admin` |
| GET | `/auth/callback` | Checks state, exchanges the code, verifies the ID token (signature, issuer, audience, expiry, nonce), checks the group, starts a session, `302` to `next` |
| POST | `/auth/logout` | Needs the session and its CSRF token (header or `csrf_token` form field). Deletes the session, `303` to Authentik end-session |

- OIDC discovery runs at the first login, not at startup, so public links never depend on
  Authentik. A failed discovery is retried on the next login: `503` and
  `link_dependency_errors_total{dependency="oidc"}`.
- While logging in, state, nonce and PKCE verifier live in `__Host-login`, signed with
  `LINK_SESSION_SECRET`, valid 10 minutes.
- The session cookie is `__Host-session`: `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`,
  12 hours. Redis holds `link:session:{sha256(id)}` with the subject, username and CSRF
  token, expiring with the cookie. No email or ID token is stored.
- Callback refusals: bad or missing state `400`, provider error `403`, token not verified
  `400`, not in the group `403`. None creates a session.
- `/auth/*` and `/api/session` share the `page` rate limit.
  See [adr/0011](adr/0011-oidc-login-with-redis-sessions.md).

## Probes

| Path | Port | Result |
|---|---|---|
| `/healthz` | 8080 | Always `200` while the process runs. Body includes the version. |
| `/readyz` | 8080 | `200` when Postgres answers a ping. `503` during shutdown. Redis is not checked, see [adr/0005](adr/0005-redis-is-a-cache.md). |
| `/metrics` | 9090 | Prometheus metrics, see [run.md](run.md#metrics) |

## Client IP

`X-Forwarded-For` is used only when the direct peer is inside `LINK_TRUSTED_PROXIES`.
Otherwise the peer address is the client IP. This decides rate limits and the visitor hash.

- The header is read from the right, skipping trusted hops; the first untrusted address is
  the client. Entries to its left were written by the client and are ignored, so a forged
  header cannot pick another IP.
- If every hop is trusted, the leftmost is used. An entry that is not an IP stops the walk
  and the peer is used.
- IPv4-mapped IPv6 addresses are reduced to IPv4, so one client is one key.
