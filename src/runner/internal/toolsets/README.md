# How the client installs a toolset

A toolset describes one development tool. It names the top-level checkout files
that declare a version, the release source, the executable, and the version probe.
When the checkout requires a tool, the client first looks through the person's
installations and its own saved versions. It downloads a release when none matches.

The client keeps a verified installation at `tools/<name>/<version>` under
`LGTM_RUNNER_STATE_DIR` or the default client state directory. It locks each
version during installation and publishes it only after a successful probe.
A failed probe of an existing version selected for installation causes the
client to remove that version and reinstall it under the lock.
Each tool has ten minutes, a two-gibibyte limit on downloads and unpacked
contents, and a limit of 100,000 unpacked entries. Direct extraction counts
implicit directories as well as files and links. The client also checks the
trees created by delegated installers before publication.
The sandbox sees the selected installation read-only.
Set `LGTM_RUNNER_INSTALL_TOOLS=0` in the client's environment to use only
existing installations.

The rules apply in all [four deployment modes](../../../../docs/modes.md).
Each machine installs for its own jobs. On Windows, the Linux worker installs
tools for itself. The available builds are Linux on 64-bit x86 or Arm and macOS
on 64-bit Arm.

## What verifies each download

| Toolset | Verification |
| --- | --- |
| Node.js and bundled npm | The Node.js distribution's Secure Hash Algorithm 256-bit (SHA-256) checksum list verifies the release archive. |
| Standalone npm | The npm registry's Subresource Integrity value verifies the package tarball. |
| pnpm | The npm registry's Subresource Integrity value verifies the launcher package and, when declared, the separate native package for the platform. |
| Yarn | The npm registry's Subresource Integrity value verifies the classic Yarn or modern Yarn package tarball. |
| Bun | The Bun release's SHA-256 checksum list verifies the platform archive. |
| Deno | The release asset's GitHub SHA-256 digest or the release's archive-specific SHA-256 sidecar verifies the platform archive. Deno 2.0.0 provides executable checksums only for its 64-bit Arm builds. |
| Go | The Go download index's SHA-256 checksum verifies the platform archive. |
| Python and uv | The uv managed Python catalog's SHA-256 value verifies the Python archive. The uv release asset's GitHub digest verifies the uv archive. |
| Rust and rustup | Rust's neighboring SHA-256 files verify the original manifest and the rustup installer. The original manifest's hashes verify the toolchain components. A new SHA-256 value covers the local manifest rewritten for offline installation. |
| Eclipse Temurin Java | Adoptium's release metadata supplies the SHA-256 checksum for the platform archive. |

The installer uses the release or registry metadata as the source of trust.

## How to add a toolset

Add a description to the built-in catalog. Give it an official release index,
the archive names for supported platforms, and the source's checksum or package
integrity value for each download. Reuse the archive installers when the layout
fits. A custom installer must keep downloads and installer state inside the
staging directory. Give the tool an executable and a version probe.

Add any checkout declarations to the data-file readers in the `devenv` package.
The common readers already recognize catalog names in `.tool-versions` and
`mise.toml`. Use a local Hypertext Transfer Protocol test server to exercise a
new release source without contacting it.
