# 0009 Stream zip downloads through the app

## Context

Recipients want a whole bundle in one click. Single files are presigned redirects (0002),
but there is no object for a whole bundle to sign. Bundles hold up to 50 files of 1 GiB.

## Options

| Option | For | Against |
|---|---|---|
| Stream: read each object and write it into the response as a zip | No extra storage; always matches the current files | Bytes pass through the pod; a rollout cuts long downloads |
| Build the zip into storage after each change, then presign it | Download is a plain redirect | Doubles storage; needs a rebuild job and cleanup; stale until rebuilt |
| No zip, only per-file downloads | Nothing to build | 50 clicks for a 50-file bundle |

## Decision

Stream with `archive/zip`, one object at a time, entries stored without compression.
Photos and videos are already compressed, so Deflate would cost CPU for almost nothing.
The download is counted once, before streaming, like presigned downloads.
A storage failure mid-stream aborts the connection (`http.ErrAbortHandler`), since the
status line is already sent.

## Measured

Local compose, 300 MiB bundle of three random 100 MiB files, two runs:
peak heap 4-5 MiB, peak RSS 28 MiB, 10.6-13.4 s. Contents identical (SHA-256).
Stopping storage mid-download ended curl with exit 18 (partial transfer); the partial
file did not open as a zip.

## Costs

- Every zipped byte crosses the pod and its egress, unlike presigned downloads.
- A rollout or shutdown cuts a zip in progress after the 25 s drain; the download was
  already counted. With a download limit, the recipient may need the limit raised.
- The server has no write timeout, so a very slow reader holds a goroutine and one storage
  connection for as long as it reads. The planned per-IP rate limit will bound how many
  one client can open; until then nothing does.

## Revisit when

- Zip traffic shows up in pod egress or CPU.
- Bundles with download limits get cut zips in practice; then count after the last byte.
