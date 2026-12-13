# How the client installs a toolset

A toolset describes one development tool. It names the top-level checkout files
that declare a version, the release source, the executable, and the version probe.
When the checkout requires a tool, the client first looks through the person's
installations and its own saved versions. It downloads a release when none matches.

The client keeps a verified installation at `tools/<name>/<version>` under
`LGTM_CLIENT_STATE_DIR` or the default client state directory. It locks each
version during installation and publishes it only after a successful probe.
The installer has ten minutes and a two-gibibyte limit for the downloads and
the unpacked tool. The sandbox sees the selected installation read-only.
Set `LGTM_CLIENT_INSTALL_TOOLS=0` in the client's environment to use only
existing installations.

The rules apply in all [four deployment modes](../../../../docs/modes.md).
Each machine installs for its own jobs. On Windows, the Linux worker installs
tools for itself. The available builds are Linux on AMD64 or ARM64 and macOS
on ARM64.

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
