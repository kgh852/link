# 0008 Thumbnails during the upload request

## Context

The gallery needs small previews. Originals can be up to 1 GiB and are streamed to storage
without buffering (0001). Decoding an image needs the whole file and a full pixel buffer.

## Options

| Option | For | Against |
|---|---|---|
| Keep the first 32 MiB of an image while it streams, decode after the upload | No second read from storage; thumbnail exists when the upload returns | Memory per upload rises by the kept bytes plus the decoded pixels |
| Read the object back from storage after the upload | Upload path unchanged | Second transfer of every image; more storage requests |
| Background goroutine or queue | Upload returns sooner | Lost on pod restart without a queue; a queue is new infrastructure |
| Thumbnail in the browser before upload | No server decoding | Trusts client output; needs the admin UI first |

## Decision

Keep up to 32 MiB of JPEG, PNG, GIF or WebP uploads in memory, then make a 480 px JPEG
with `golang.org/x/image/draw` (CatmullRom). Guards:

- Read only the header first and refuse over 25 megapixels, so decompression bombs cost nothing.
- One thumbnail at a time per process (a one-slot channel), so concurrent uploads do not add
  up their pixel buffers.
- EXIF orientation is read by a small parser (`internal/thumbs/orientation.go`) because the
  standard decoder ignores it and the usual helper libraries are unmaintained.
- Any failure leaves the file without a thumbnail; the upload still succeeds.

## Measured

Three concurrent uploads of a 25 MP PNG, two runs each:

| | Peak heap | Wall time |
|---|---|---|
| No slot | 547-612 MiB | 4.1-5.8 s |
| One slot | 422-463 MiB | 8.0-9.1 s |
| One slot, `GOMEMLIMIT=300MiB` | 275 MiB | 8.4-8.7 s |

## Costs

- Uploads of large images wait for each other's thumbnail (about 3 s per 25 MP PNG).
- Images over 32 MiB or 25 MP, HEIC and video get an icon.
- The pod needs more memory than the upload path alone (see run.md, Memory).

## Revisit when

- HEIC previews are wanted (needs cgo or an external decoder, which breaks the static image).
- Admin uploads become frequent enough that the slot wait is noticeable.
