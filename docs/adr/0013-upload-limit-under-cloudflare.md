# 0013 Keep uploads under Cloudflare's body limit

## Context

go.rlarngus.club is proxied by Cloudflare on the Free plan, which rejects request bodies over
100 MB with `413` before they reach the origin; only Enterprise can raise it. Uploads stream
through the app (0001), so every upload is one request body. `LINK_MAX_FILE_SIZE` defaults
to 1 GiB. Downloads are redirects to storage and are not affected.

## Options

| Option | For | Against |
|---|---|---|
| `LINK_MAX_FILE_SIZE=90MiB` in lab | One value, no code | No single file above 90 MiB |
| Separate DNS-only upload host | Up to 1 GiB, no code | Exposes the origin IP; the origin can no longer accept only Cloudflare, which is what makes `X-Forwarded-For` trustworthy |
| Chunked upload: the page sends parts under the limit, the app uploads each as an S3 multipart part | Up to 1 GiB behind Cloudflare | Upload state across requests, cleanup of abandoned multipart uploads, a resumable protocol to test |
| Paid plan | No code | 200 MB on Business, cost for one admin |

## Decision

90 MiB in lab. 95 MiB would be 99.6 MB before multipart headers, too close to the limit.
The app default stays 1 GiB: the limit belongs to the edge in front of it, not to the app.

## Costs

- Videos and large archives must be split or shared another way.

## Revisit when

- A file above 90 MiB actually has to be shared more than once: build chunked upload.
- The host stops being proxied or the plan changes.
