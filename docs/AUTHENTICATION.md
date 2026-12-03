# Authentication

SimpleNVR has no default password. The first login is created on first start; see [first-run setup](browser-first-run-setup.md).

## Login file

Login details are stored in `/recordings/.auth/credentials.json` (mode 0600), with the password hashed using Argon2id. Set `NVR_AUTH_FILE` to use another path, on storage that is kept between restarts. Back this file up securely. SimpleNVR will not start if the file is invalid, is a symlink, or can be read by other users.

## Signing in

Open `/auth/login` over HTTPS. Sessions are kept in memory, so a restart signs everyone out. They end after 20 minutes idle or 8 hours total by default; see the README to change this. To sign out, use `/auth/logout`.

Login attempts are limited to one per second across all users.

Changing the password or event token signs out existing sessions on their next request. Streams that are already open are not cut off.

## Event token

The event token only works for `POST /api/events/trigger`. It cannot open the dashboard or read recordings. Create or replace it with:

```sh
docker compose run --rm simplenvr auth rotate-event-token
```

The token is printed once and only its hash is stored. Keep it in Home Assistant secrets, not in Git.

## Reverse proxies

- Use HTTPS and keep the browser's original `Host` header.
- SimpleNVR does not trust proxy identity headers.
- Browser cookies and authorization headers are never passed on to cameras or go2rtc.
- Requests that change data must be `POST`, and cross-origin browser requests are blocked.
