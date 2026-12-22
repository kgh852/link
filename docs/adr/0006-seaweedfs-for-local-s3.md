# 0006 SeaweedFS for local and CI object storage

## Context

Production uses OCI Object Storage. Local runs and CI need an S3-compatible server in a
container. The original plan was MinIO, the usual choice. MinIO stopped publishing
community Docker images in October 2025 and ships the community edition as source only;
the server repository was later reported archived.

## Options

| Option | For | Against |
|---|---|---|
| MinIO from source or a community rebuild | Familiar | No upstream images; rebuilds are third-party binaries with no maintenance promise |
| SeaweedFS (`chrislusf/seaweedfs`) | Maintained, one container, S3 API with multipart | Less common than MinIO was |
| Garage | Small, maintained | Needs a layout and key setup step before the first request |
| Fake S3 in tests only | No container | Never exercises multipart, abort or path-style addressing |

## Decision

SeaweedFS `4.59`, started with `server -s3 -volume.max=100 -master.volumeSizeLimitMB=64`,
for compose and CI. The defaults (10 volumes, 7 reserved per bucket) failed CI with two buckets. Unit tests still use a fake
behind the `Objects` interface; the `internal/objects` adapter and one end-to-end test run
against the real server.

## Costs

- SeaweedFS is not OCI. Behaviour that only OCI has (checksum headers, path-style quirks) is
  not covered. Uploads send checksums only when an operation requires them, because non-AWS
  stores have rejected the SDK's default CRC32 headers; a test asserts the headers are absent,
  but whether OCI needs this must be confirmed against the real bucket on first deploy.
- CI starts it with `docker run` because service containers cannot pass a command.

## Revisit when

- SeaweedFS stops publishing images, or a test passes locally and fails against OCI.
