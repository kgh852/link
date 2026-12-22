# HTTP

## Public

| Method | Path | Result |
|---|---|---|
| GET | `/` | `302` to `LINK_HOME_URL`, or `404` when it is empty |
| GET | `/robots.txt` | `Disallow: /` for every crawler, so shared links stay out of search results |
| GET | `/{code}` | URL link: `302` to target with `Cache-Control: no-store`. Bundle: gallery, or password form if locked |
| POST | `/{code}/unlock` | Checks the password, sets the unlock cookie, `303` back to `/{code}` |
| GET | `/{code}/f/{fileID}` | Counts a download, `302` to a presigned GET (`attachment`) |
| GET | `/{code}/t/{fileID}` | `302` to the thumbnail's presigned GET |
| GET | `/{code}/zip` | Streams every file as one zip |

Unknown code: `404` page. Disabled, expired or over the download limit: `410` page.
A failed lookup returns `500` without details; the cause is logged.

`no-store` keeps browsers from remembering the redirect, so disabling a link or changing
its target applies to people who opened it before.
See [sharing.md](sharing.md#access-checks) for the order of checks.

Public routes are limited to `LINK_RATE_LIMIT` per client IP (default `60/m`), `429` above it.

## Admin

All admin routes need a session whose ID token had `LINK_ADMIN_GROUP` in `groups`.
No session: `401`. Session without the group: `403`. Requests that change state also need
the `X-CSRF-Token` header.

| Method | Path | Result |
|---|---|---|
| GET | `/admin` | Admin page |
| GET | `/api/links` | List links, with search and paging |
| POST | `/api/links` | Create a URL link: `{target_url, code?, expires_at?}` |
| POST | `/api/bundles` | Create a bundle: `{title, code?, password?, expires_at?, max_downloads?}` |
| POST | `/api/bundles/{id}/files` | Upload one file (multipart) |
| DELETE | `/api/bundles/{id}/files/{fileID}` | Delete one file |
| PATCH | `/api/links/{id}` | Change expiry, disabled, password or target URL |
| DELETE | `/api/links/{id}` | Delete the link and its objects |
| GET | `/api/links/{id}/stats?range=7d` | Aggregated clicks, see [stats.md](stats.md) |

## Auth

| Path | Result |
|---|---|
| `/auth/login` | Starts Authorization Code + PKCE with state and nonce |
| `/auth/callback` | Exchanges the code, verifies the ID token, checks the group, starts a session |
| `/auth/logout` | Deletes the session, redirects to Authentik end-session |

## Probes

| Path | Port | Result |
|---|---|---|
| `/healthz` | 8080 | Always `200` while the process runs. Body includes the version. |
| `/readyz` | 8080 | `200` when Postgres and Redis answer a ping. `503` during shutdown. |
| `/metrics` | 9090 | Prometheus metrics, see [run.md](run.md#metrics) |

## Client IP

`X-Forwarded-For` is used only when the direct peer is inside `LINK_TRUSTED_PROXIES`.
Otherwise the peer address is the client IP. This decides rate limits and the visitor hash.
