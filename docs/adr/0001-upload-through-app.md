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
part size (16 MiB) and concurrency (2), so memory per upload stays near 32 MiB no matter
the file size.

## Costs

- Upload throughput is limited by the pod's network and CPU.
- A pod restart mid-upload loses that upload; the admin retries the file.

## Revisit when

- OCI supports bucket CORS on the S3 API, or storage moves to a provider that does.
- Uploads by people other than the admin are added.
