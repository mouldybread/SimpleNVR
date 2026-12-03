# First-run setup

The first time SimpleNVR starts with no login saved, it opens a setup page instead of the dashboard.

1. Start SimpleNVR: `docker compose up -d`.
2. Read the one-time setup code: `docker compose logs simplenvr`.
3. Open `https://HOST:PORT/auth/setup` (the main page redirects there).
4. Enter the setup code, a username, and a password twice.
5. Use the sign-in link on the finish page.

Passwords must be at least 15 characters, at most 1024 bytes, and have no line breaks.

## Good to know

- Treat the logs as private while setting up. Anyone with the code can create the login.
- The code changes on every start. If you restart before finishing, read the new code.
- Setup is rate limited to one attempt per second.
- Nothing records and the dashboard is not available until setup is finished.
- Setup does not sign you in. Sign in on the next page.
- Once a login exists, the setup page cannot create or replace it.

## Starting over

To reset the login without the browser, stop SimpleNVR and run:

```sh
docker compose run --rm simplenvr auth set-password admin
```

Or delete `recordings/.auth/credentials.json` and start SimpleNVR to see the setup page again. Only do this if you control the recordings folder.
