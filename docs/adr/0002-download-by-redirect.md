# 0002 Download by presigned redirect

## Context

Files can be up to 1 GiB. The app runs with a 256 MiB memory limit on a small cluster.

## Options

| Option | For | Against |
|---|---|---|
| Proxy bytes through the app | Bucket stays fully private, URL never leaves the app | All download bandwidth and time held by the pod |
| `302` to a presigned GET | Bytes go straight from storage to the visitor; no CORS needed for a redirect | The presigned URL works for anyone holding it until it expires |

## Decision

Redirect single-file downloads and thumbnails to presigned GET URLs valid for
`LINK_PRESIGN_TTL` (10 minutes). The file name is set with `ResponseContentDisposition`.

Zip downloads are the exception: the app streams them because there is no object to sign
([0009](0009-stream-zip-through-the-app.md)).

## Costs

- A copied presigned URL keeps working until it expires, even after the link is disabled.
  The 10-minute TTL bounds this.
- The download count increases when the URL is issued, not when the transfer finishes.

## Revisit when

- A leaked presigned URL becomes a real concern; shorten the TTL first.
