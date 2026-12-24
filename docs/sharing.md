# Sharing

## Short links

A short link redirects `go.rlarngus.club/{code}` to a target URL.

- The admin may pick the code, for example `/blog`. Otherwise a random code is generated.
- URL links never expire unless the admin sets `expires_at`.
- Lookups are cached in Redis for `LINK_CACHE_TTL`. Any change to a link deletes its cache
  entry, so edits apply on the next request.

## Bundles

A bundle is a titled set of files behind one code.

- Up to `LINK_MAX_BUNDLE_FILES` files (default 50), each up to `LINK_MAX_FILE_SIZE` (default 1 GiB).
- The admin uploads files one at a time; the admin page shows progress per file.
- The stored content type is sniffed from the first 512 bytes. The browser's type and the
  file extension are ignored, so an HTML file named `photo.jpg` is stored as `text/html`.
- File names keep only the part after the last `/` or `\`, lose control characters and are
  cut to 255 bytes. Names are for display and download only; object keys are
  `bundles/{bundleID}/{fileID}` and never contain user input.
- A password is stored as an argon2id hash (19 MiB, 2 passes, 1 lane: the OWASP baseline).
- Two uploads racing at the file limit can both pass the count check. With one admin this
  is accepted.

### Upload failures

| Failure | Result |
|---|---|
| Stream breaks or exceeds the size limit | The multipart upload is aborted; nothing is stored |
| Object stored, database insert fails | The object is deleted; if that fails too, `link_dependency_errors_total{dependency="s3"}` rises and the key is logged |
| File deleted, object delete fails | The row is gone and the file disappears; the object stays and is reported the same way |
| Link deleted, object delete fails | Same: the link and its rows are gone, leftover objects are logged and counted |
- Visitors see a gallery, can download any single file, or download everything as one zip.
- Bundles live until the admin deletes them. The API still accepts `expires_at` for a link
  that should stop working on a date; the admin pages no longer set one.

### Thumbnails

- Made for JPEG, PNG, GIF and WebP (by sniffed type). Longest side 480 px, never upscaled,
  stored as JPEG at `{object key}.thumb.jpg`. The original width and height are stored for layout.
- Made during the upload: the first 32 MiB of an image are kept in memory while it streams
  to storage, then decoded. Larger images get an icon.
- Images over 25 megapixels get an icon. Only the header is read to decide, so a tiny file
  claiming huge dimensions costs nothing.
- EXIF orientation is applied, so portrait phone photos are upright.
- One thumbnail is made at a time per process; other uploads wait for the slot.
- Other types (HEIC, video, archives) and failed decodes show a file icon instead.
  A failed thumbnail never fails the upload.
- Thumbnails need the same access as the gallery (unlocked, not expired or disabled) and do
  not count as downloads. See [adr/0008](adr/0008-thumbnails-during-upload.md).

## Codes

- Generated codes are 6 base62 characters from `crypto/rand`. A collision retries with a new
  code, up to 5 attempts.
- A chosen code is 1 to 64 characters of `A-Z a-z 0-9 - _`. A taken chosen code is an error,
  never silently replaced.
- Codes are case-sensitive: `Blog` and `blog` are different links.
- Reserved, in any letter case: `admin`, `api`, `auth`, `static`, `healthz`, `readyz`.
  `robots.txt` and `favicon.ico` can never be codes because `.` is not allowed.
- Targets must be absolute `http` or `https` URLs. `javascript:`, `data:` and other schemes
  are refused, so a short link can never run script in the recipient's browser.

## Access checks

Every public request runs these checks in order:

| Check | Fails with |
|---|---|
| Code exists | `404` |
| Not disabled | `410` |
| Not past `expires_at` | `410` |
| `download_count` below `max_downloads` (downloads and zip only) | `410` |
| Password unlocked, if set | Password form |

A zip download counts as one download.

### Zip

- The app reads each object from storage and writes it straight into the response, one
  file after another, uncompressed (`Store`). Memory stays at the copy buffer, whatever
  the bundle size; zip64 is used above 4 GiB.
- The archive is named after the bundle title, or the code when there is none.
- Entry names are made unique ignoring case (`a.jpg`, `A (2).JPG`), because macOS and
  Windows file systems ignore case. Empty, `.` and `..` names become `file`.
- If storage fails mid-stream, the connection is cut instead of finishing the response, so
  the browser reports a failed download rather than saving a broken zip.
  `link_dependency_errors_total{dependency="s3"}` rises and the error is logged.
  A recipient closing the connection is neither counted nor logged.
- See [adr/0009](adr/0009-stream-zip-through-the-app.md).

The download limit is enforced by one `UPDATE ... WHERE download_count < max_downloads`, so
concurrent downloads cannot overshoot it (tested: 20 concurrent requests, limit 5, exactly 5
allowed). The count is always read from Postgres, never from the Redis cache.

## Passwords

- Stored as argon2id hashes.
- `POST /{code}/unlock` sets a signed cookie for that code only, valid for 12 hours
  ([adr/0007](adr/0007-stateless-unlock-cookie.md)). It is `HttpOnly`, `Secure`,
  `SameSite=Lax` and scoped to `Path=/{code}`. Changing the password ends every unlock.
- Unlock attempts are limited to 5 per minute per client IP.

## Expiry and cleanup

A background job runs every `LINK_CLEANUP_INTERVAL` (default 1 hour). It deletes bundles
whose expiry passed more than `LINK_RETENTION_AFTER_EXPIRY` ago (default 24 hours):
objects in storage first, then the database row. Files and clicks go with the row.

The grace period lets the admin extend a link that expired by mistake.
