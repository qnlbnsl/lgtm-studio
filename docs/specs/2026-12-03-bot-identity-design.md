# Stage 2: the bot identity for pushes and pull requests

This document is a design.
It completes sprint B of part 9, `docs/specs/2026-12-02-rest-of-the-website-design.md`, which says that agents push as a bot but not how the bot exists.
It was written on 2026-12-03 against the code at commit `b144c270`, with the owner, and it was not reviewed.
Every field number of an existing message is written as "next free", because the orchestrator merges the contract changes of designs that are made at the same time.

## Words used in this design

- **GitHub's application programming interface (API)** is GitHub's REST interface at `api.github.com`.
- **A GitHub App** is an application registered on GitHub that acts with its own permissions. Its acting user is named `<slug>[bot]`, which is the bot.
- **The manifest flow** is GitHub's way to register an App from a prepared description, the manifest, in one visit to GitHub.
- **An installation** is one App installed on one GitHub account, with access to all of that account's repositories or to a chosen list.
- **An installation token** is a token that GitHub gives an App for one installation. It lasts one hour.
- **A JSON Web Token (JWT)** is the short signed statement with which the App proves itself to GitHub before it asks for an installation token.
- **The owner's user token** is the token that GitHub gives an App when the owner authorizes the App to act as the owner. It lasts 8 hours, and a refresh token renews it.
- **A personal token** is a personal access token of the owner's GitHub account, pasted into Settings → Connections, as today.
- **App mode** and **Token mode** are the two ways in which the server uses GitHub. Exactly one of them is in use at a time. Rules 1 to 3 define them.
- **Publishing a commit** is creating a copy of a local commit on GitHub through GitHub's API, so that GitHub signs it.
- **GNU Privacy Guard (GPG)** is the program that signs commits with an OpenPGP key. **Secure Shell (SSH) signing** is Git's other common way to sign, with an SSH key.
- **A forge** is a service that hosts Git repositories, such as GitHub, GitLab, Forgejo or Bitbucket.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-17 | The owner allows no attribution line in a commit or a pull request. |
| 2026-11-24 | The server reaches GitHub through a GitHub App. Agents push and open pull requests as the App's bot, unless the owner chooses "Me" for the service or for one project. |
| 2026-11-25 | Secrets live in OpenBao, beside PostgreSQL in the stack. |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-12-02 | No tool of LGTM Studio pushes an agent's branch with the owner's credentials, and agents never push (isolation design, rule 13). |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. |
| 2026-12-03 | The server uses GitHub in one of two ways, App mode or Token mode. Only the way to get a token differs between them. |
| 2026-12-03 | The owner may connect Apps and personal tokens at the same time. When both are connected, a server-wide choice on Settings → Connections decides which way is in use. Only one way is in use at a time, and no client and no project chooses. |
| 2026-12-03 | The server forwards a token to the client for each push. There is no Git proxy on the server. This was the designer's choice, which the owner left open. |
| 2026-12-03 | In App mode, "Me" uses the owner's authorization of the App, so pushes and pull requests appear as the owner. |
| 2026-12-03 | Every App is private. Each GitHub account and each organization gets its own App, created from the website. A public App is kept for a paid managed service later. |
| 2026-12-03 | A repository on a forge other than GitHub pushes with the machine's own Git credentials. Support for other forges comes later, with a documented way for the community to add a forge through a pull request. |
| 2026-12-03 | In App mode, agents' commits and the client's merges are created through GitHub's API with the installation token. GitHub signs them, they show as Verified for the App's bot, and no signing key is held anywhere. |
| 2026-12-03 | In Token mode, the client signs with the owner's own Git configuration. When that configuration uses GPG, unlocking the key is the owner's responsibility. |
| 2026-12-03 | In App mode, the bot is the default and posts as itself. "Me" applies only when the owner chooses it for the service or for a project, and its signing then follows the owner's own environment. |
| 2026-12-03 | No Git command of an agent or of the client ever waits on a signing prompt. If signing would prompt, the commit fails with a clear error instead of hanging. |
| 2026-12-03 | The client adds no wrapper and no option to the owner's signing program. It signs purely by the owner's Git configuration as it stands. |
| 2026-12-03 | Unlocking the owner's GPG key from the website with its passphrase is a feature for later. |

## What happens today

These facts were read in the code at `b144c270`.

- **GitHub accounts connect by a personal token.** `ConnectGitHub` in `src/server/internal/connections/service.go` checks the pasted token with `GET /user`, writes a row of `github_accounts`, and stores the token in OpenBao under `github/<login>`. The table holds no GitHub user ID (`src/server/internal/connections/migrations/0001_*.sql`).
- **`GetPushToken` exists and refuses the bot.** `HandOutPushToken` in `src/server/internal/connections/push_token.go` checks that the folder belongs to the asking machine, reads the project's choice, and answers "This server cannot create the GitHub App bot yet." for the bot (line 37). For "Me" it forwards the stored personal token with a use-by time of one hour.
- **The client can fetch a token, and nothing uses it yet.** `Calls.GetPushToken` in `src/client/internal/link/calls.go:380` validates the token and registers it with the output filter. No code of the client pushes. The paired check pushes with the token itself.
- **The identity of "Me" uses an address without the user ID.** `settings.Git` in `src/server/internal/settings/store.go:278` builds `<login>@users.noreply.github.com`. GitHub links that address only for accounts made before July 2017.
- **The identity reaches commits through Git settings.** `IdentityArgs` in `src/client/internal/folders/merge.go:550` sets `user.*`, `author.*` and `committer.*`. `identityArgs` in `src/client/internal/checkout/git.go:780` uses it for the owner's commits and updates.
- **Tokens are limited to 1,024 bytes.** The server's `maxTokenBytes` in `src/server/internal/connections/service.go:51` and the client's check in `src/client/internal/link/calls.go:392` both refuse a longer token.
- **The OpenBao policy already covers nested GitHub secrets.** `deploy/openbao-server-policy.hcl` grants `lgtm/data/server/github/*` and `lgtm/metadata/server/github/*`, and the wildcard matches deeper paths.
- **The agent's Git settings hold only a name and an address.** The sandbox gives each agent a `.gitconfig` with `user.name` and `user.email` from the owner's global settings, and nothing else (isolation design, rule 42; `src/client/internal/sandbox/plan.go:164`). The owner's keys stay hidden from agents (isolation design, rule 6).
- **The mock shows App installations.** `Connections` in `src/frontend/src/screens/service.tsx:2991` lists accounts as Personal or Organization with "All repositories" or a count, and one "Bot" row with `lgtm-studio-mayaokafor[bot]` (line 3018). `RealConnections` (line 3028) is the personal-token page of the Go server.
- **The bot checks of B1 are skipped.** `BotIdentityAndPushToken` in `src/linktest/stage_two_rest_b_settings_test.go:106` skips with "The design leaves GitHub App setup to an owner decision." The stand-in GitHub of `src/linktest/s1_repo_github_test.go:25` answers only `GET /user` and `GET /user/repos`.
- **The server has a seam for GitHub's API only.** `GitHubAPI` in `src/server/internal/app/start.go:141` points the connections service at a stand-in. Nothing points at a stand-in of `github.com` itself.

## What GitHub publishes

These facts come from GitHub's documentation on 2026-12-03.

- **The manifest flow takes three steps within one hour.** The page posts a `manifest` field to `https://github.com/settings/apps/new`, or to `https://github.com/organizations/<org>/settings/apps/new`, with an optional `state`. GitHub redirects to `redirect_url` with a `code`. The server sends `POST /app-manifests/{code}/conversions` and receives the App's ID, slug, client ID, client secret, webhook secret and private key in Privacy-Enhanced Mail (PEM) form. [Registering a GitHub App from a manifest](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest)
- **The manifest names the App's setup.** Its fields are `name`, `url` (required), `hook_attributes`, `redirect_url`, `callback_urls`, `setup_url`, `description`, `public`, `default_events`, `default_permissions`, `request_oauth_on_install` and `setup_on_update`. (same page)
- **A private App can be installed only on the account that owns it.** [Making a GitHub App public or private](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/making-a-github-app-public-or-private)
- **An installation token lasts one hour and can be narrowed.** `POST /app/installations/{id}/access_tokens`, authorized with the App's JWT, takes `repositories` or `repository_ids` and `permissions`. A token cannot exceed the installation's repositories or the App's permissions. [Generating an installation access token](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app)
- **Installation tokens are getting longer.** From 2026-04-27, GitHub moves new installation tokens to a stateless format `ghs_APPID_JWT`, and an application must not expect 40 characters. (same page)
- **GitHub verifies a bot's commits only when GitHub makes them.** "Signature verification for bots will only work if the request is verified and authenticated as the GitHub App or bot and contains no custom author information, custom committer information, and no custom signature information, such as Commits API." [About commit signature verification](https://docs.github.com/en/authentication/managing-commit-signature-verification/about-commit-signature-verification)
- **The commit endpoint takes several parents and reports verification.** `POST /repos/{owner}/{repo}/git/commits` takes `message`, `tree`, `parents` (more than one for a merge), and optional `author`, `committer` and `signature`. Without `author`, the author is the authenticated user and the current date. The reply holds a `verification` object with `verified` and `reason`. It needs the "Contents" permission at write. [REST API endpoints for Git commits](https://docs.github.com/en/rest/git/commits)
- **A commit pushed with plain Git is not verified unless it was signed locally.** GitHub signs commits made in its web interface with its own key, and a pushed unsigned commit has no verification status. [About commit signature verification](https://docs.github.com/en/authentication/managing-commit-signature-verification/about-commit-signature-verification)
- **A bot's commit address uses the bot's user ID.** The address `<id>+<slug>[bot]@users.noreply.github.com` attributes a commit to the bot, with the ID from `GET /users/<slug>[bot]`.

## What the owner observes when this part is done

- **Connect GitHub offers two ways.** Settings → Connections shows "Connect GitHub". Its dialog offers "Create a GitHub App" for the owner's account or for a named organization, and "Use a personal token".
- **Both ways can be connected, and one is in use.** When Apps and personal tokens are both connected, Connections shows a small choice of the way in use. Pushes follow that choice from the next push on.
- **Creating an App takes one visit to GitHub.** GitHub's page shows the App's name, which the owner may edit. After "Create GitHub App", GitHub asks where to install it and then asks the owner to authorize it. The owner lands back on Connections.
- **Each account shows its bot.** A row shows the account, Personal or Organization, its access, the repositories tracked here, the bot's name, whether "Me" is authorized, and links to the App and the installation on GitHub.
- **The bot's commits are Verified.** In App mode the bot is the default. With "The bot", the commits of agents and the merges of LGTM Studio appear on GitHub with the bot's picture, the bot as author, and the Verified mark.
- **"Me" pushes as the owner.** In App mode, "Me" applies only where the owner chose it, for the service or for a project. With "Me", and in Token mode, the commits appear as the owner. They are Verified when the owner's own Git settings sign them.
- **Token mode has only "Me".** The "Pushes and pull requests appear as" control and the project's "On GitHub, appear as" are not shown.
- **Another forge pushes as the machine does.** A repository whose remote is not on GitHub pushes with the machine's own Git credentials.
- **A locked key never hangs work.** A push that needs a locked GPG key ends within seconds as errored, and the bell says "Signing needs the key unlocked on <machine>."

## The rules

### Two modes

1. **Apps and personal tokens may be connected at the same time.** Each connected account records how it was connected: through an App, or by a personal token. One GitHub account may be connected both ways.
2. **One way is in use, for the whole server.** App mode uses only the accounts connected through Apps. Token mode uses only the accounts connected by a personal token. The way in use is the service setting `github_mode`. No client and no project has a choice of its own.
3. **The way in use follows the connections.**
   - With only one kind connected, that kind is in use, and the setting is not shown.
   - With both kinds connected, Settings → Connections shows the choice between "GitHub App" and "Personal token". The first connection of the second kind does not change the way in use.
   - Removing the last account of the way in use switches to the other kind when it is connected.
   - A change of the way applies to the next `GetPushToken` and the next start. A token kept in memory for the other way is not handed out.
   - With no account connected, neither way is in use, and the checkout's own Git identity and credentials stay, as today.
4. **Only the way to get a token differs.** After the server has a token, the push, the identity and the output filter are the same in both modes, except for signing (rules 40 to 52).

### Creating an App

5. **An App is created for one account.** The dialog offers the owner's own account or an organization by name. The owner must be an administrator of that organization on GitHub, and GitHub enforces this.
6. **The server makes the manifest.** `StartGitHubApp` creates a random `state` of 32 bytes, stores its SHA-256 digest with the organization and an expiry of one hour, and returns the address to post to with the `state`, and the manifest.
7. **The manifest has these values.**
   - `name`: `lgtm-studio-<account>`, cut to GitHub's limit of 34 characters. The owner may edit it on GitHub's page.
   - `url`: the server's public address.
   - `redirect_url`: `<public address>/github/app/created`.
   - `setup_url`: `<public address>/github/app/installed`, with `setup_on_update: true`.
   - `callback_urls`: `[<public address>/github/app/authorized]`.
   - `request_oauth_on_install`: `true`, so that installing leads straight to the owner's authorization.
   - `public`: `false`.
   - `default_permissions`: `contents: write`, `pull_requests: write`, `workflows: write` and `metadata: read`.
   - `default_events`: empty, and no `hook_attributes`. The server needs no webhook.
8. **The page posts the manifest from the browser.** The website builds a form with the field `manifest` and submits it to the returned address, as GitHub's documentation shows.
9. **The created route converts the code.** `GET /github/app/created` requires the owner's signed-in session. It checks the `state` against a stored, unexpired digest and deletes that digest. It sends `POST /app-manifests/{code}/conversions` and reads `GET /users/<slug>[bot]` for the bot's user ID.
10. **The created route stores the App.** It writes a row of `github_apps` and stores the private key and the client secret in OpenBao. The webhook secret is dropped. It then redirects the browser to `https://github.com/apps/<slug>/installations/new`.
11. **The authorized route finishes the connection.** Because of `request_oauth_on_install`, GitHub sends the browser to `GET /github/app/authorized` with a `code` and the `installation_id` after the installation. The route exchanges the code at `https://github.com/login/oauth/access_token` with the App's client ID and secret. It reads `GET /user` with the owner's user token for the login and the user ID.
12. **An installation must be the owner's.** The route accepts the installation only when `GET /user/installations`, read with the owner's user token, lists it for this App. It then reads the installation's account, its kind and its repository selection.
13. **The authorized route stores the connection.** It writes or updates the account's row connected through an App, writes the installation into the App's row, and stores the owner's user token and refresh token in OpenBao. It redirects the browser to `/settings?section=connections`.
14. **The installed route records changes.** `GET /github/app/installed` with `setup_action=update` rereads the installation's repository selection. With `setup_action=install` and no `code`, it records the installation and leaves "Me" unauthorized.
15. **Removing an account deletes what the server holds.** It deletes the rows and the secrets of the account and its App. GitHub has no call that deletes an App, so the row's link to the App on GitHub stays visible until removal, where the owner can delete the App.

### Storage

16. **`github_accounts` gains three columns and a new key.** The columns are `user_id bigint`, the account's GitHub user ID; `kind`, `personal` or `organization`; and `via`, `app` or `token`. The key becomes `login_key` with `via`, so that one GitHub account may have a row of each kind.
17. **A new table `github_apps` holds one row for each App.** Its columns are `app_id bigint` as the key, `login_key` as a reference to the account's row with `via = 'app'` and deletion in cascade, `slug`, `client_id`, `bot_user_id bigint`, `installation_id bigint` (empty until installed), `all_repositories boolean`, `repository_count integer`, `owner_authorized boolean` and `created_at`.
18. **A new table `github_app_states` holds the open manifest flows.** Its columns are the SHA-256 digest of the `state`, the organization or empty, and `expires_at`. A row past its expiry is refused and deleted.
19. **OpenBao holds the secrets.** `github/apps/<app_id>` holds the private key and the client secret. `github/apps/<app_id>/owner` holds the owner's user token, its expiry, the refresh token and its expiry. `github/<login>` keeps a personal token, as today. The policy does not change.
19a. **The service settings gain the way in use.** `github_mode` holds App mode, Token mode or neither, by rule 3.

### Choosing the account and its identity

20. **A remote on GitHub is `github.com/<account>/<repository>`.** The server reads the account from the repository's remote. Any other host is another forge (rules 53 to 55).
21. **In App mode, the bot is the default and posts as itself.** "The bot" uses the App of the repository's account. The identity is `<slug>[bot]` with the address `<bot_user_id>+<slug>[bot]@users.noreply.github.com`.
22. **"Me" applies only when the owner chooses it.** In App mode, "Me" is used only where the owner explicitly chose it, for the service or for a project, and its signing then follows the owner's own environment (rules 47 to 52). In App mode, "Me" is the owner's authorization of the App of the repository's account. In Token mode, it is the first account connected by a personal token, as today. The identity is `<login>` with the address `<user_id>+<login>@users.noreply.github.com`.
23. **`settings.Git` takes the repository.** It returns the choice and the identity for the repository's account, so that `StartAgent`, merges and the owner's Git calls get the identity of rule 21 or 22.
24. **No `Co-authored-by:` line is added.** Agent credit lines are removed under the existing setting of part 9.

### Tokens

25. **`GetPushToken` keeps its request.** The reply gains `machine_credentials`, `push_path`, `repository` and `api_base` (see the contract).
26. **The bot's token is an installation token for one repository.** The server signs a JWT with the App's private key: algorithm RS256, `iat` 60 seconds in the past, `exp` 9 minutes ahead, and `iss` the client ID. It sends `POST /app/installations/{id}/access_tokens` with `repositories: [<repository>]` and `permissions` of `contents`, `pull_requests` and `workflows` at write.
27. **The server keeps an installation token in memory.** The key is the installation and the repository. A kept token is handed out until 10 minutes before GitHub's `expires_at`. A restart forgets every kept token.
28. **The reply carries GitHub's expiry.** For an installation token, `expires_at` is GitHub's. For the owner's user token, it is the earlier of GitHub's expiry and one hour. For a personal token, it is one hour, as today.
29. **The owner's user token is renewed before it ends.** Within 10 minutes of its expiry, the server sends the refresh token to `https://github.com/login/oauth/access_token`. GitHub replaces the refresh token on each use, so the server writes the new pair to OpenBao while it holds the account row's lock.
30. **A repository outside the installation is refused.** The reply is "The App of <account> cannot reach <repository>."
31. **A token of up to 8,192 bytes is accepted.** The limit rises on the server and on the client, for GitHub's longer token format.
32. **A token is never stored or logged.** The rules of part 6 for a secret apply to every token, as they apply today.

### Pushing

33. **The client pushes, and agents never do.** The client process runs outside the sandbox. A push is the link command `PushBranch`, which names the folder, the local branch and the remote branch.
34. **Each push asks for a token.** The client calls `GetPushToken` before each push and forgets the token after it.
35. **A Git push carries the token in its environment.** The client runs `git push` with `http.extraHeader` set to `Authorization: Basic <base64 of x-access-token:<token>>` through `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_0` and `GIT_CONFIG_VALUE_0`. The token is never on a command line and never in a file.
36. **An Actions run's `GITHUB_TOKEN` is the same kind of token.** The rule of part 9 stays.
37. **Pull requests are opened by the server.** The server holds the token, so it sends `POST /repos/{owner}/{repo}/pulls` itself after the client's push. This changes part 9's rule that the client receives a token for each pull request. Which screen opens a pull request stays with the merge review of part 9.
38. **A push that GitHub refuses as not a fast-forward ends as errored.** The message is "The branch moved on GitHub." Nothing is pushed with force.
39. **`push_path` decides how the client pushes.** `GIT` is a plain `git push` (rules 35, 47 and 48). `GITHUB_API` is publishing (rules 40 to 46). The server sends `GITHUB_API` only for "The bot" in App mode.

### Publishing in App mode with the bot

40. **Local commits stay unsigned.** Agents commit inside the sandbox, and the client makes its merges locally, all without a signature.
41. **A push publishes every commit that GitHub lacks.** The client fetches the remote branch, then lists the commits of the local branch that no remote-tracking reference reaches, oldest first, with `git rev-list --reverse --topo-order`. A commit that already has a published copy is skipped.
42. **Each commit is published in four calls or more.**
    1. The client reads the changes against the first parent with `git diff-tree -r --raw --no-renames -z`. A root commit is read against the empty tree.
    2. The client uploads each added or changed file and each symbolic link target with `POST /repos/{o}/{r}/git/blobs`, encoded in base64, at most four at a time. A submodule entry keeps its commit ID.
    3. The client creates the tree with `POST /repos/{o}/{r}/git/trees`. `base_tree` is the published tree of the first parent, and a deleted path has `sha: null`.
    4. The client creates the commit with `POST /repos/{o}/{r}/git/commits`, with the message, the tree and the parents. Each parent is replaced by its published copy, and a parent already on GitHub stays. The request has no `author`, no `committer` and no `signature`.
43. **The trees must match.** A tree with the same content has the same ID in Git. When GitHub's tree ID differs from the local tree ID, the push ends as errored with "GitHub's tree differs from the local tree."
44. **The commit must be verified.** When the reply's `verification.verified` is false, the push ends as errored with "GitHub did not sign the commit: <reason>." Nothing moves the remote branch.
45. **The branch moves last.** After the last commit, the client sends `PATCH /repos/{o}/{r}/git/refs/heads/<branch>` with `force: false`, or `POST /repos/{o}/{r}/git/refs` for a new branch. It then fetches the branch and records each copy as the reference `refs/lgtm/published/<local commit ID>`. A crash before the branch moves leaves unused objects on GitHub and nothing else, and the next push publishes again.
46. **Published commits carry the time of the push.** A custom date is custom author information, which GitHub's verification forbids. The local commits keep their own dates.

### Signing outside App mode

47. **The client signs purely by the owner's Git configuration.** In Token mode, in App mode with "Me", and on other forges, Git signs as the owner's Git configuration on that machine stands. The client adds no wrapper, no setting and no option to the signing program. It reads only `commit.gpgSign`, to know whether a signature is wanted.
48. **The client's own commits are signed when they are made.** Merges, the owner's commits, updates and integrations are signed at creation when `commit.gpgSign` is true.
49. **Agents' commits are signed again at the push.** The sandbox gives agents no key (isolation design, rule 6). When `commit.gpgSign` is true, the push re-creates each commit that the remote lacks with `git commit-tree -S`, keeping its tree, its message, its author and committer, and their dates. Parents map through `refs/lgtm/published/`, as in rule 45. The client then pushes the new tip with `git push`.
50. **Without signing settings, nothing is re-created.** The push is a plain `git push`.
51. **Unlocking a GPG key is the owner's task.** The client never asks for a passphrase. Unlocking from the website is a feature for later.

### No command waits on a signing prompt

52. **Signing never hangs.**
    - Agents hold no key, so the agent's `.gitconfig` gains `commit.gpgSign=false`, `tag.gpgSign=false` and `push.gpgSign=false`, beside `user.name` and `user.email`.
    - Every Git command of the client that may sign runs without a terminal: with `GIT_TERMINAL_PROMPT=0`, with standard input from `/dev/null`, and in a new session without a controlling terminal.
    - Every such command has a limit of 30 seconds. At the limit, the client kills its process group.
    - A failed or stopped signature fails the commit or the push with "Signing needs the key unlocked on <machine>." The bell shows the same statement.

### Forges other than GitHub

53. **Another forge pushes with the machine's own credentials.** `GetPushToken` answers `machine_credentials: true` and no token. The client runs `git push` with the checkout's own Git settings.
54. **Another forge signs by rules 47 to 52.**
55. **Another forge has no pull requests and no "appear as" setting.** The project's "On GitHub, appear as" is not shown for such a repository. The identity is the checkout's own Git identity, as today.

### Failures

56. **The manifest code is too old.** After one hour, the conversion fails, and Connections shows "GitHub's answer expired."
57. **The state does not match.** Connections shows "GitHub's answer did not match this server."
58. **GitHub refuses the App.** A JWT or installation token answered with 401 or 404 marks the account refused. The push ends as errored, and the bell shows "GitHub refused the App of <account>."
59. **The owner's authorization has ended.** When the refresh token is refused, "Me" for that account becomes unauthorized. The row shows "Not authorized" and an "Authorize on GitHub" button. A push as "Me" ends as errored with "The owner's authorization of <account> ended."
60. **GitHub limits the rate.** On 403 or 429 with a rate-limit header, the client waits until GitHub's reset time, at most 15 minutes, and then ends the push as errored with "GitHub's rate limit stopped the push."

### The website

61. **The Connect dialog has two choices.** It always offers "Create a GitHub App" with "My account" or an organization field, and "Use a personal token".
61a. **A choice of the way in use appears with both kinds.** When Apps and personal tokens are both connected, Connections shows a small segmented choice, "GitHub uses: GitHub App | Personal token", which saves `github_mode`. With one kind, it is not shown. Each account row shows how it was connected.
62. **An account row connected through an App** shows the account and its kind, its access, the repositories tracked here, the bot's name, "Me" authorized or not, and links to the App and to the installation on GitHub, and Remove.
63. **The bot name moves into each row.** The mock has one "Bot" row, but each account has its own App, so each row shows its own bot. This is a visible change from the mock.
64. **Token mode hides the choice of identity.** While Token mode is in use, "Pushes and pull requests appear as" and "On GitHub, appear as" are not shown. They return, with their saved values, when App mode is in use again.

## The contract

| File or message | Change |
|---|---|
| `lgtm/v1/connections.proto`, `ConnectionService` | Add `rpc StartGitHubApp(StartGitHubAppRequest) returns (StartGitHubAppResponse)` and `rpc AuthorizeGitHubApp(AuthorizeGitHubAppRequest) returns (AuthorizeGitHubAppResponse)`. |
| `StartGitHubAppRequest` | `optional string organization = 1`; empty means the owner's account. |
| `StartGitHubAppResponse` | `string post_address = 1`, with the `state`; `string manifest = 2`, the JSON text. |
| `AuthorizeGitHubAppRequest`, `AuthorizeGitHubAppResponse` | `string login = 1`; the reply has `string address = 1`, GitHub's authorization page with a new `state`. |
| `GithubMode` | `UNSPECIFIED = 0`, none; `APP = 1`; `TOKEN = 2`; prefixed `GITHUB_MODE_`. |
| `GithubAccountKind` | `UNSPECIFIED = 0`, `PERSONAL = 1`, `ORGANIZATION = 2`; prefixed `GITHUB_ACCOUNT_KIND_`. |
| `ListGitHubAccountsResponse` | Add `GithubMode mode_in_use` [next free], the way in use by rule 3. |
| `GitHubAccount` | Add `GithubMode connected_by`, `GithubAccountKind kind`, `bool all_repositories`, `uint32 repository_count`, `string bot_name`, `string app_link`, `string installation_link` and `bool owner_authorized` [next free, in this order]. |
| `DisconnectGitHubRequest` | Add `GithubMode connected_by` [next free], because one login may have a row of each kind. |
| `lgtm/v1/settings.proto`, `ServiceSettings` | Add `GithubMode github_mode` [next free]. The server refuses a save of a way that has no connected account. |
| `lgtm/link/v1/link.proto`, `GetPushTokenResponse` | Add `bool machine_credentials`, `PushPath push_path`, `string repository` (`owner/name`) and `string api_base` [next free, in this order]. `PushPath`: `UNSPECIFIED = 0`, `GIT = 1`, `GITHUB_API = 2`, prefixed `PUSH_PATH_`. |
| `lgtm/link/v1/folders.proto` | New command `PushBranch` with `string folder_id = 1`, `string branch = 2` and `string remote_branch = 3`. Its result `PushBranchResult` has `string remote_commit = 1` and `uint32 published = 2`, the number of commits published or signed again. |
| Server routes | `GET /github/app/created`, `/github/app/installed` and `/github/app/authorized`. They are plain HTTP routes of the website's address and need the owner's session. |
| Server seams | `GitHubWeb` beside `GitHubAPI` in `src/server/internal/app/start.go`, for a stand-in of `github.com`. |

## Work items

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| bot-K | Contract | The contract above, with the generated code. | `src/contracts/proto/lgtm/v1/{connections,settings}.proto`; `src/contracts/proto/lgtm/link/v1/{link,folders}.proto`; the generated code under `src/contracts/gen/`; the generation list in `scripts/` | Nothing |
| bot-S | Server | Both kinds of connection side by side, the way in use and its switch on removal; the manifest, the three routes and the authorization; the tables; the JWT, installation tokens and their memory; the owner's user token and its renewal; `GetPushToken` for both modes and other forges; the identity of rules 21 and 22; the opening of pull requests; the token limit. | New `src/server/internal/connections/{apps,manifest,routes,jwt,installation_tokens,user_tokens,pulls}.go`; new `src/server/internal/connections/migrations/0002_github_apps.sql`; `src/server/internal/connections/{service,push_token,github}.go`; `src/server/internal/settings/{store,service}.go` (`Git` and `github_mode` only); `src/server/internal/agents/{workers,lead}.go` and `src/server/internal/projects/merge.go` (the repository passed to `Git` only); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` (wiring and the `GitHubWeb` seam) | bot-K |
| bot-C | Client | `PushBranch`; the Git push with the token in the environment; publishing through GitHub's API; signing purely by the owner's Git configuration and signing again at a push; the published references; Git commands that may sign run without a terminal under the 30-second limit; the agent's Git settings; the token limit. | New `src/client/internal/publish/{push,github_api,resign,published}.go`; new `src/client/internal/signing/{wanted,noterminal}.go`; `src/client/internal/link/{calls,commands}.go`; `src/client/internal/folders/merge.go` and `src/client/internal/checkout/git.go` (signing only); `src/client/internal/sandbox/{plan.go,seatbelt_darwin.go}` and the writer of the agent's `.gitconfig` (the three settings and the environment only) | bot-K |
| bot-W | Website | The Connect dialog with two choices and the manifest form; the choice of the way in use when both kinds are connected; the rows of App connections with bots, links and "Authorize on GitHub"; the hidden identity choices of Token mode and of other forges. | `src/frontend/src/screens/service.tsx` (Connections and the project's "On GitHub, appear as" only); `src/frontend/src/server/connections.ts`; `src/frontend/src/texts/en.json`; a new `src/frontend/e2e/github-app.spec.ts` | bot-K. Browser checks wait for bot-S. |
| bot-X | Stack | The stand-in GitHub for Apps, and the checks G1 to G6. | `src/linktest/s1_repo_github_test.go` (the stand-in only); new `src/linktest/bot_identity_{standin,test}_test.go`; `src/linktest/stage_two_rest_b_settings_test.go` (removing the skip only) | bot-S, bot-C, bot-W |

## Paired checks

The paired checks run the real server and the real client against a real PostgreSQL database and OpenBao, with the stand-in harness and a stand-in GitHub.
The stand-in GitHub serves `github.com` and its API from one loopback address.
It keeps a real bare repository for each stand-in repository, writes blobs, trees and commits into it with Git, and answers `verification.verified: true` only for a commit request authorized by an installation token without `author`, `committer` or `signature`.

| Check | Outcome | What is observed |
|---|---|---|
| G1 | The bot is created and pushes Verified | The manifest flow, the installation and the authorization end with an account row with the bot's name. A worker commits, and the commit's author and committer are the bot. `PushBranch` publishes two commits and a merge. The stand-in's branch holds three commits with the same trees, the right parents and the verified answer. The installation token reaches only that repository. The skipped `BotIdentityAndPushToken` of B1 runs and passes. |
| G2 | "Me" in App mode | The project chooses "Me". A push is a Git push with the owner's user token. Under a controlled clock the token is renewed, the new refresh token is stored, and the old one is refused by the stand-in. |
| G3 | Both ways and the choice between them | With the App of G1 connected, a personal token of the same login connects too. App mode stays in use, and Connections shows the choice. The owner chooses "Personal token": the next push is a Git push with that token as the owner, and the identity choices are hidden. The owner chooses "GitHub App" again: the next push publishes as the bot, and the identity choices return with their saved values. A save of a way without accounts is refused. Removing the App's account switches the server to Token mode. |
| G4 | Signing by the owner's configuration | Token mode with an SSH signing key in the test home's Git configuration. The client's merge is signed, and the signing program receives no option from the client. A worker's unsigned commit is signed again at the push with the same tree, author and dates. With a GPG key that is locked, the push ends as errored within 35 seconds with "Signing needs the key unlocked on <machine>", and no process of the signing command is left. The scripted agent's commit is unsigned, and its `.gitconfig` turns signing off. |
| G5 | Another forge | A repository whose remote is a local bare repository gets `machine_credentials` and pushes with the machine's own settings. |
| G6 | Failures | An expired code, a wrong `state`, a revoked App, a repository outside the installation, an ended authorization and a rate limit each give their statement, and the bell entry where rules 58 and 59 name one. A push after the stand-in moved the branch ends with "The branch moved on GitHub." |
| Browser | The Connections page | The dialog's two choices, the form posted to the stand-in, an account row of each kind, "Authorize on GitHub", and the identity choices hidden in Token mode. |

## Visible changes from the mock

- The "Bot" row of Connections becomes a column of each account row (rule 63).
- The Connect dialog gains the choice between an App and a personal token (rule 61).
- Connections gains the choice of the way in use when both kinds are connected (rule 61a).
- "Pushes and pull requests appear as" and "On GitHub, appear as" are hidden in Token mode and, for the project setting, on another forge (rules 55 and 64).

## Additions for later

These are recorded in `docs/features.md` and no work item builds them.

- Unlocking the owner's GPG key from the website with its passphrase, because an agent waiting on a passphrase prompt hangs.
- Support for other forges as providers, with a documented way for the community to add one through a pull request.
- A public GitHub App for a paid managed service.
- A personal token for a scope that the App cannot have, while the App stays the main way.

## Consequences to know

- **Local and published commit IDs differ for the bot.** The local branch keeps unsigned commits, and GitHub holds signed copies. `refs/lgtm/published/` maps one to the other, so a later push publishes no commit twice.
- **Pulling GitHub's history into a local branch brings the copies.** A local merge of a remote branch can then hold a commit and its copy with the same changes. The merge is clean, because the changes are equal, and the published history stays without duplicates because of the mapping.
- **A large push costs many API calls.** Each commit costs two calls and one for each changed file. An installation has at least 5,000 calls an hour.
