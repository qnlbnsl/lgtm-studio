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
It uses a scripted agent and a temporary Git repository.
Each installation has its own loopback ports, password and runner identity.

The command prints one line of JavaScript Object Notation when the website answers and the server sees the runner online.
Open `address` in a fresh browser profile.
The file named `password` in `folder` holds the sign-in password.
Keep the launcher and its caller alive while using the candidate.

Save `build` with the test result.
Compare it with the value at `/.candidate/build` on that website.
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

## Choose the database

The local profile uses SQLite by default.
For the dedicated profile, use `scripts/candidate start --postgres FILE`.
The file must contain a PostgreSQL connection string for the disposable `lgtm_store_test` database.
Use the numeric loopback host, an explicit port and only the option `sslmode=disable`.
The paired test fixture creates a separate database and a test vault.
The launcher ignores the coordinating installation's database settings.
