# The desktop app of LGTM Studio

The desktop app opens the website in a window of its own.
It signs in with the server's password from a file, so the owner types no password.
A link to another site, such as GitHub's device page, opens in the owner's browser.

This first version runs in development mode only.
It loads the website from the Vite server of `src/frontend`, so an edit of the website reloads the window at once.
The Vite server may run on another computer of the local network.

## What the window trusts

The Vite server signs its own certificate.
The window trusts that certificate only for the website's host, and only when its SHA-256 fingerprint matches the setting `certificate`.
Every other certificate gets Chromium's own check.

The sign-in runs in an isolated world of the window.
The request carries the website's origin, so the server sets the session cookie that the website uses.
The website's own code never sees the password.

The window may write to the clipboard for the website's copy buttons.
It asks for no other permission.

## Run it

The app installs on its own with npm, outside the pnpm workspace.
A computer that only runs the app needs Node and this folder, and no other package of the repository.

1. On the computer that serves the website, start the server stack, then start the website with the server behind it:

   ```
   cd src/frontend
   LGTM_SERVER_BEHIND=http://127.0.0.1:<server port> pnpm dev
   ```

   The server must accept the website's origin.
   For the stack in `deploy/`, set `LGTM_WEB_PUBLIC_ORIGIN` to the Vite server's address, such as `https://<host>:4179`.

2. On the same computer, print the fingerprint of the Vite server's certificate:

   ```
   openssl x509 -in src/frontend/.cert/cert.pem -outform der | openssl dgst -sha256 -binary | base64
   ```

3. On the computer that runs the app, write the server's password into a private file, and write `src/desktop/local.json`:

   ```
   {
     "url": "https://<host>:4179",
     "certificate": "sha256/<fingerprint from step 2>",
     "passwordFile": "<path of the password file>"
   }
   ```

   Git ignores `local.json`.
   The environment variables `LGTM_DESKTOP_URL`, `LGTM_DESKTOP_CERTIFICATE` and `LGTM_DESKTOP_PASSWORD_FILE` take the place of its fields.

4. Install and start the app:

   ```
   cd src/desktop
   npm ci
   npm start
   ```

The terminal says whether the window signed in.
An edit of the website reloads the window by itself.
An edit of `main.mjs` takes a restart of the app.

## What comes later

- The app starts the server and the client of the Personal path itself.
- The app reads the local secret of the server instead of a password file.
- The app is packaged for macOS, Windows and Linux.
