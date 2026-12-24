# How the runner selects development tools

On 2026-12-12, the owner chose per-repository tool selection for agent and test launches.
The runner reads the checkout at launch.
It applies the selected search path only to the child process.
A change to a pin takes effect on the next launch.

The same rules apply in all [four deployment modes](../../../../docs/modes.md).
With one runner, the agent and the test job select from that machine.
With several runners, the test runner selects from its own installations after unpacking the source.
The server's location makes no difference.
An Actions run uses the requested commit, even when the original folder has uncommitted edits.

## Which files select the tools

| File at the checkout root | What the runner checks |
| --- | --- |
| `.nvmrc` and `.node-version` | Each file can pin a numeric Node.js major, minor or patch version. |
| `package.json` | The `engines.node` range must agree with the other Node.js pins. The `packageManager` field can pin an exact stable npm, pnpm, Yarn or Bun version. |
| `go.mod` and `go.work` | Each `go` directive sets a minimum. An explicit numeric `toolchain` directive pins an installed Go release. |
| `.python-version` and `pyproject.toml` | The version file can pin Python. The `project.requires-python` field declares a Python version range. |
| `rust-toolchain.toml` and `rust-toolchain` | The file can request the stable Rust channel or a numeric release. |
| `.java-version` and `.sdkmanrc` | The files can select a Java feature or release version. |
| `.dvmrc` and `deno.json` | The version file or an explicit `engines.deno` field can select a Deno release. |
| `.tool-versions` and `mise.toml` | The files can select versions of the built-in toolsets. |

The runner accepts stable numeric versions, partial versions, wildcards and common comparison ranges.
It rejects executable configuration, unsupported version aliases and symbolic links in place of the listed files.
A Corepack hash suffix must be well formed.
The version probe cannot verify the hash of the original distribution archive.

## Where the runner looks for tools

The runner first searches the person's installations and then its own toolsets.
It checks the trusted search path and common installation directories.
It skips Corepack dispatchers and probes executables outside the checkout.
When no installation matches, it asks the [toolset installer](../toolsets/README.md)
for a matching release. It reports any tools that remain missing together,
including the locations checked and the reason an installation could not finish.
Set `LGTM_RUNNER_INSTALL_TOOLS=0` in the runner's environment to use only
existing installations.

The server checks the machine's reported versions against a suite's minimums before dispatch.
The executing runner checks the precise checkout requirements and the approved suite together.
A conflicting pin or a missing installation stops the job before its preparation commands.
The initial capability report cannot guarantee that every exact pin is present.

## How to verify the installed tools on Linux

The regular tests provide synthetic tools.
The following optional check needs Bubblewrap, a default Node.js installation, Node.js 24, Node.js 26.13.0, pnpm 12.16.1 and Go 1.26.11.
It runs the same two temporary checkouts through the agent and test sandboxes.
It then checks the default Node.js version again.

```sh
LGTM_TEST_INSTALLED_TOOLS=1 go test -count=1 -v ./src/runner/internal/agents -run '^TestInstalledCheckoutTools$'
```
