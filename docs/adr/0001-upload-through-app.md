# 0001 Upload through the app

## Context

Bundle files go to OCI Object Storage through its S3-compatible API. The common pattern is
a presigned PUT so the browser uploads straight to the bucket. That needs bucket CORS,
which the OCI S3-compatible API does not reliably support.

## Options

| Option | For | Against |
|---|---|---|
| Presigned PUT from the browser | No upload traffic through the app | Needs CORS on the bucket |
| Stream through the app with multipart upload | No CORS, size and type checked server-side | Upload bandwidth and memory go through the app |
| Buffer to disk, then upload | Simple retries | Needs a writable volume; breaks the read-only root filesystem |

## Decision

Stream through the app. The request body is piped into an S3 multipart upload with a fixed
part size (16 MiB) and concurrency (2), so memory stays fixed no matter the file size
(measured below: about 74 MiB of heap, not the 32 MiB first estimated).

## Costs

- Upload throughput is limited by the pod's network and CPU.
- A pod restart mid-upload loses that upload; the admin retries the file.

## Revisit when

- OCI supports bucket CORS on the S3 API, or storage moves to a provider that does.
- Uploads by people other than the admin are added.

## Measured

2026-12-22, local image (`--read-only`, linux/amd64) against SeaweedFS, four 300 MiB
uploads in a row, sampled from `/metrics` every 0.1 s:

| | Value |
|---|---|
| Heap in use, idle before the first upload | 18 MiB RSS |
| Heap in use, peak during an upload | 74 MiB (runs 3 and 4 equal) |
| Heap in use, idle after uploads | 74 MiB: the uploader keeps its part buffers for reuse |
| Process RSS, peak | 160 MiB, including freed heap not yet returned to the OS |
| Goroutines after uploads | 15-16, same as before |

The original estimate of part size x concurrency (32 MiB) was too low; the uploader holds
more buffers than it sends at once. Memory does not grow per upload, so this is a fixed cost,
not a leak. Size the pod memory limit from the RSS figure.
