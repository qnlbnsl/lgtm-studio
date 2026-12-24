# The interface of LGTM Studio

This folder holds the interface that the desktop app shows, and that a web server of your own can hand out, in Preact 11, Vite and TypeScript (TSX).
The desktop app in `src/client/electron/` ships the built files.
A Studio server never sends them.
The client, the server and the runner meet only through the contract in `src/contracts/`.

Design work happens here. A screen's rules are in `design/DESIGN.md`.

## How it reaches a server

The interface talks to one server at a time.
In the desktop app, the interface and the calls share one address, and the app passes the calls on to the server.
A build can fix the address with the environment variable `VITE_LGTM_SERVER`.
When that is not set, the first screen asks for the address and remembers the answer.

An address is a name or an Internet Protocol (IP) address, with a port when it has one.
A server on this computer is reached over `http`. Port 80 is `http`. Every other address is `https`.
A full address such as `http://192.0.2.5:8787` is used as written.
`/` means the page's own address. The program that serves the page then passes the calls on to a server.
A build with `VITE_LGTM_SERVER=/` is a static site for [your own web server](../../../deploy/README.md#host-the-interface-on-your-own-web-server).

Only `src/server/` knows how a call reaches the server.
`src/server/api.ts` makes the typed clients, and `src/server/sync.ts` keeps the store in step with the server.
A screen never builds a request itself.

## How to run it

Run `pnpm install` from the repository root once.
Run `LGTM_SERVER_BEHIND=http://127.0.0.1:8787 pnpm --filter @lgtm/ui dev` with the address of a Studio server, and open `https://127.0.0.1:4179/`.
Choose to connect to a server, and type `/` as its address.
An edit reloads the page.

The development server speaks HTTPS with a certificate it signs itself, so the browser warns once.
It needs `openssl`, and it keeps the certificate in `.cert/`, which git ignores.
The routes after the `#` are such as `#/home` or `#/p/<project>/board`.

Other scripts:

- `pnpm --filter @lgtm/ui build` writes the finished page to `dist/`.
- `pnpm --filter @lgtm/ui typecheck` checks the types with the repository's pinned compiler.

The browser tests are in `e2e/`.
`e2e/support/studio/` holds a server that answers the contract from plain records, with a small workspace for tests.

## Where its files and fonts are

The stylesheets are in `src/css/`.
The fonts are in `assets/public/fonts/`, as symbolic links to `third_party/inter` and `third_party/jetbrains-mono`, so each font is served with its licence file.
The editor imports the CodeMirror bundle from `third_party/codemirror`.

## Rules for the code

- A screen's look follows `design/DESIGN.md`. A change to a screen is checked at 1440 and at 1000 pixels, in dark and in light.
- Write `class`, not `className`. Use `onInput` for typing and `onChange` for the committed value.
- Import from `preact` and `preact/hooks` only. Do not use `preact/compat`, Signals or `defaultProps`.
- Write the unit in every style value, such as `'12px'`, because Preact 11 no longer adds `px`.
- The data model and the store's state are typed in `src/types.ts`. Component props are typed.
- The interface names no person. The foot of the sidebar shows the server's address. A test record that needs a person's name uses Maya Okafor.
- Preact 11 writes a data attribute whose value is `false` as `"false"`. The styles depend on its absence, so `src/lib.tsx` keeps the old rule.

## Moves between the screens

`design/flows.md` lists every move between the screens and where a Back button belongs.
A new link between two screens is added to that document in the same change.
