# Stats

Each public hit writes one row to `clicks`. The admin reads them per link at
`GET /api/links/{id}/stats?range=7d`, grouped by hour, country, browser, OS and referrer.

## What a click records

| Field | Source | Notes |
|---|---|---|
| `action` | Route | `view`, `redirect`, `download` or `zip` |
| `file_id` | Route | Downloads only |
| `country` | Header named by `LINK_COUNTRY_HEADER` | Empty when the header is not configured. No GeoIP database. |
| `browser`, `os`, `device` | `User-Agent` | Parsed, the raw string is not kept |
| `referer_host` | `Referer` | Host only, never the path or query |
| `visitor_hash` | See below | |

## What it never records

- The client IP address.
- The full `User-Agent` or `Referer`.
- Any cookie or account identifier of the visitor.

## Visitor hash

`visitor_hash` is the first 16 hex characters of
`sha256(ip + user_agent + date + LINK_SESSION_SECRET)`.

- The same visitor gets the same hash for one UTC day, so daily unique visitors can be counted.
- The date changes the hash every day, so visitors cannot be followed across days.
- The IP cannot be recovered without the secret. Rotating `LINK_SESSION_SECRET` also breaks
  same-day uniqueness for that day.

## Write path

Clicks never block a response. Handlers push them into a buffered channel; a writer inserts
them in batches every second or every 100 rows, whichever comes first.

When the buffer is full the click is dropped and `link_clicks_dropped_total` increases.
On shutdown the buffer is flushed before the process exits.
