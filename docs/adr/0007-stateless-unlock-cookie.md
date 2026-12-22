# 0007 Stateless unlock cookie

## Context

A password-protected bundle must stay open for the recipient after one correct password,
without accounts. Downloads and the gallery both check it.

## Options

| Option | For | Against |
|---|---|---|
| Session ID in a cookie, state in Redis | Can be revoked one by one | Unlocks break when Redis is down, against [0005](0005-redis-is-a-cache.md); more state to expire |
| HMAC-signed cookie: expiry + signature over code, expiry, password hash | No server state; works with Redis down | A single cookie cannot be revoked before it expires |
| Password in every request | Nothing stored | Re-typing for every file; password in browser history or forms |

## Decision

HMAC-SHA256 with `LINK_SESSION_SECRET` over `code`, expiry and the stored password hash.
Cookie `unlock`, `Path=/{code}`, 12 hours, `HttpOnly`, `Secure`, `SameSite=Lax`.

- Binding the code means a cookie for one bundle does not open another.
- Binding the password hash means changing the password revokes every unlock at once,
  which covers the "revoke" need.
- `Secure` is always set; browsers accept it on `http://localhost`, so local runs still work.

## Costs

- Rotating `LINK_SESSION_SECRET` ends every unlock (and later every admin session).
- One leaked cookie works for up to 12 hours unless the password changes.

## Revisit when

- Per-recipient revocation or audit is needed.
