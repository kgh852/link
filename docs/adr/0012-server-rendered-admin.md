# 0012 Server-rendered admin pages with one small script

## Context

One admin manages links and uploads files. The page must work under the existing CSP
(`script-src 'self'`, no inline script or style), ship inside the single binary, and stay
maintainable by one person who mostly writes Go.

## Options

| Option | For | Against |
|---|---|---|
| `html/template` pages + one vanilla JS file | Same renderer as the public pages, auto-escaping, embedded, no toolchain | Interactions are hand-written; full reload after each change |
| SPA (React, Vue) built into `web/` | Rich interactions | Node toolchain in CI and the image build, dependency updates, a second language for one screen |
| htmx | Partial updates with little script | A vendored library to update, and the JSON API would need HTML twins |
| Plain HTML forms without script | No JS at all | No upload progress, PATCH and DELETE need method overrides, CSRF form fields everywhere |

## Decision

Pages are rendered on the server from the link service, the same data the API returns.
`admin.js` only calls the existing JSON API with the CSRF token from a meta tag and reloads.
Upload progress uses `XMLHttpRequest`, one file at a time, so a failed file is reported
next to its name and the rest still go up.

Pages and API share the session but differ when it is missing: pages redirect to login and
come back, the API answers `401` so scripts never follow a redirect to Authentik.

## Costs

- The script has no automated tests in CI; its calls are the API, which is tested, and the pages
  are tested for the data attributes it reads. It was driven once in headless Edge over the
  DevTools protocol: create, upload with thumbnail, edit, file and link delete, error display.
- A change reloads the page instead of updating in place.

## Revisit when

- The admin needs live views (upload queues across tabs, charts that refresh): consider htmx.
- A second person edits the frontend regularly: a toolchain may pay for itself.
