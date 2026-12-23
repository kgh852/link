# 0011 OIDC login with server-side sessions in Redis

## Context

Only the admin creates links and uploads files. The lab already runs Authentik for single
sign-on. The admin API must be safe on the public internet: no shared passwords, and a way
to end a session before it expires.

## Options

| Option | For | Against |
|---|---|---|
| Authentik OIDC, session ID cookie, session in Redis | SSO and MFA from Authentik; logout and revocation are a key delete | Admin depends on Redis |
| Authentik OIDC, session in a signed cookie (like 0007) | No storage | A stolen cookie works until it expires; logout only asks the browser |
| Authentik OIDC, session in Postgres | Survives a Redis flush | New table, migration and cleanup job for one user |
| Traefik forward-auth / oauth2-proxy in front of `/api` | No auth code in the app | Another component to run; CSRF and the group check still need the app, and tests cannot cover it |
| Local password | No Authentik dependency | One more secret to manage, no MFA |

## Decision

Authorization Code with PKCE, state and nonce, through `coreos/go-oidc` and
`golang.org/x/oauth2` rather than hand-written JWT checks. Discovery is lazy: the first
login fetches it, so a down Authentik never stops the public site from starting. Only
ID tokens whose `groups` claim holds `LINK_ADMIN_GROUP` get a session.

The session ID is 32 random bytes in `__Host-session`; Redis stores the SHA-256 of it, so a
Redis dump cannot be replayed as cookies. Each session has its own CSRF token for
state-changing requests, on top of `SameSite=Lax`.

When Redis fails the admin API answers `503`, unlike the cache (0005) and rate limits
(0010) which degrade. Letting requests through would skip authentication, and the public
site does not depend on admin sessions.

## Costs

- A Redis flush or restart without persistence logs the admin out. Logging in again is one
  redirect through Authentik.
- Group membership is checked at login only. Removing the admin from the group takes
  effect when the session ends (12 hours at most) or on logout.
- Compatibility with the real Authentik (claims in the ID token, end-session) is only
  tested against a fake provider until the first lab deploy.

## Revisit when

- More than one admin, or roles beyond admin: check groups per request.
- Redis gets persistence or is replaced: no change needed here, sessions move with it.
