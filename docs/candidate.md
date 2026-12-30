# Test Studio in a separate installation

On 2026-12-22, the owner chose a separate installation for testing changes to Studio itself.
In every deployment mode, the coordinating Studio keeps the task if the candidate crashes.

## Start a candidate from a Linux checkout

Use Git, Python 3, the Go version in `go.mod` and the Node.js version for the website.
Install the website dependencies with `pnpm install --frozen-lockfile`.
Prepare the Go modules with `go mod download`.
A sandbox needs these inputs inside its own boundary.
A source archive can include the modules from `go mod vendor`.

Run `scripts/candidate start` in the foreground.
It builds the website, server and runner from this checkout.
The server and runner run in the paired test program with test credentials.
The scripted agent uses a temporary Git repository and runs outside the agent sandbox.
The candidate cannot verify startup of the shipped programs or the sandbox rules.
Builds use a private folder in `/var/tmp`.
Inside a sandbox, this path leads to the sandbox's temporary storage.
The launcher deletes the compiler cache after compilation.
Each installation has its own loopback ports, password and runner identity.

The command prints one line of JavaScript Object Notation when the website answers and the server sees the runner online.
Open `address` in a fresh browser profile.
The file named `password` in `folder` holds the sign-in password.
Keep the launcher and its caller alive while using the candidate.

Startup fails if the Git commit or working tree status differs between the start and end of the build.
Save `build` and `digests` with the test result.
Compare them with the values at `/.candidate/build` on that website.
The digests use the 256-bit Secure Hash Algorithm (SHA-256).
They cover the server test program, the runner executable and the built website.
The website digest covers each relative file name in sorted order, followed by a zero byte and the file's binary digest.
Each launch gets a new identifier even if the commit is unchanged.
An archive without Git metadata reports `null` for both `commit` and `dirty`.

## Restart the server or remove the candidate

Use the printed folder for `FOLDER` in the same sandbox.
Run `scripts/candidate status FOLDER` to check the connection.
Run `scripts/candidate step FOLDER` once to pause a scripted turn after its first message.
Run `scripts/candidate restart FOLDER` to replace the server while keeping its data and the running agent.
Run `scripts/candidate finish FOLDER` to release the turn and read its output.

Run `scripts/candidate remove FOLDER` to stop the installation and delete its files.
The supervisor also cleans up when the caller exits.
After an interruption, `scripts/candidate list` shows marked folders and whether they are active.
The same removal command accepts a leftover folder with its original mark.
A failed removal can leave a hidden folder whose name begins with `.lgtm-remove-`, and the list does not show it.
The mark guards only against accidental removal.
Anyone who can write as the same user can reproduce it.

## Play the agents of a candidate

Run `scripts/candidate start --follow` when the scripted agents must do more than one fixed step.
Every agent then waits for its actions, and the caller decides each action after the result of the one before it.
This holds for the first 200 turns of each process that plays an agent.
After these turns, the process answers by itself, and a new process counts from the start again.
The printed line has one more value, `markers`, which names a folder.
A file `START-agent.json` in that folder names the agent of each start.
Write the actions of a start as the files `START-do-1`, `START-do-2` and so on, and rename each into place when it is complete.
The numbers continue in the agent's next turn.
An action is one object in JavaScript Object Notation, for example `{"text": "Hello"}`, `{"where": "place"}` or `{"call": {"tool": "list_tasks", "result": "tasks"}}`.
A call writes its result to the file `START-` followed by the name in `result`.
The action `{"end": true}` ends the turn.
The type `action` in `src/server/integration/link/testdata/stand-in/main.go` lists every action.

## What the tests prove

Run `node --test deploy/test/candidate.test.mjs` to test the launcher.
It builds and starts three installations with SQLite, needs a browser, and needs no container.
Do not change the checkout while it runs, because the launcher refuses a build whose files changed.
It checks two installations side by side, a restart of the server during a turn, the removal after a crash, and one agent that the caller plays.
No automatic check runs this test.
Run `python3 deploy/test/candidate_test.py` for the fast checks of the launcher, which the pull request also runs.
Neither test covers `--postgres`, a candidate inside the sandbox of an agent, or a real agent that uses a candidate.

## Choose the database

The local profile uses SQLite by default.
For the dedicated profile, use `scripts/candidate start --postgres FILE`.
The file must contain a PostgreSQL connection string for the disposable `lgtm_store_test` database.
Use the numeric loopback host, an explicit port and only the option `sslmode=disable`.
The paired test fixture creates a separate database and a test vault.
The launcher ignores the coordinating installation's database settings.
