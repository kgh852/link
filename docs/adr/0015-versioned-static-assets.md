# 0015 Content-hashed static asset URLs

## Context

After v0.1.2 the production admin page rendered new HTML with the old stylesheet and script.
Cloudflare caches `.css` and `.js` by default; with no `Cache-Control` from the app it
served `/static/site.css` with `cf-cache-status: HIT`, `Age: 5640` and its own
`max-age=14400`. HTML is not cached, so every release mixed new pages with old assets for up
to four hours, and the new admin script was missing.

## Options

| Option | For | Against |
|---|---|---|
| Version in the URL from a hash of the file, cache versioned URLs for a year | Deploys change the URL, no purge; old pods and new pods each serve the version they link | A template function and a small handler |
| Purge Cloudflare on every release | No code | A Cloudflare token in CI, and browsers still hold their copies |
| `Cache-Control: no-cache` on everything | Simple | Every page view revalidates the assets |

## Decision

`web.Assets` hashes each embedded static file at startup (SHA-256, 12 hex characters);
templates link `/static/<name>?v=<hash>`. A request with the current hash gets
`public, max-age=31536000, immutable`; any other request gets `no-cache`. Cloudflare keys
its cache on the query string, so a new hash is a new object.

## Costs

- During a rolling update an old pod may receive a request for the new hash and answer with
  its own file under `no-cache`; the next page view asks again.

## Revisit when

- Assets move to a CDN bucket or get a build step: use hashed file names instead.
