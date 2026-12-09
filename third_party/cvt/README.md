# The Claude sign-in terminal emulator

The decision on 2026-12-08 replaces the original hand-written terminal screen with [Charm's terminal emulator](https://github.com/charmbracelet/cvt), pinned at version 1.0.0.
The suggested `github.com/charmbracelet/x/vt` module is deprecated in favor of this maintained successor.
The successor preserves the terminal emulator interface and carries the Apache License, version 2.0.
This licence is compatible with the repository's GNU Affero General Public License, version 3.
The module is an ordinary Go dependency.
No implementation source is copied into this folder.
The emulator's unchanged licence text is in `LICENSE`.
The unchanged upstream attribution from the version 1.0.0 tag is in `NOTICE` and the repository's `NOTICE`.
The unchanged licence texts of the added transitive dependencies are in `DEPENDENCY-LICENSES`.
The checksums are pinned in `go.sum`.

## The documentation checked before integration

The integration was checked against the [versioned package documentation](https://pkg.go.dev/charm.land/cvt@v1.0.0), its README, and the downloaded pinned source.
The source revision is `dc8a47660f0521d839f9c19921797ea61a0efe17`.
The adapter calls `NewEmulator`, `Write`, `CellAt`, `CursorPosition`, `SetScrollbackSize`, `SetLogger`, and `Close`.
The emulator handles cursor movement, tabs, erasure, scrolling, and delayed wrapping.
The adapter admits only the operations for which its credential-cell provenance is supported.
Wide or combining glyphs and unsupported controls end the attempt with instructions to paste a setup token.
While a printed character at the right margin leaves an automatic wrap pending, any control or escape sequence other than a carriage return or a line feed also ends the attempt.
This rule applies to every row, including credential continuation rows.
The adapter reads final screen cells and joins only observed automatic wraps.
It never publishes the emulator's raw rendering or terminal replies.
A one-line scrollback limit bounds unused history.

## The added dependency versions

- `charm.land/cvt` is pinned at `v1.0.0`.
- `github.com/charmbracelet/colorprofile` is pinned at `v0.4.3`.
- `github.com/charmbracelet/ultraviolet` is pinned at `v0.0.0-20261125122737-8ed499892fb4`.
- `github.com/charmbracelet/x/ansi` is pinned at `v0.12.0`.
- `github.com/charmbracelet/x/exp/ordered` is pinned at `v0.1.0`.
- `github.com/charmbracelet/x/term` is pinned at `v0.2.2`.
- `github.com/charmbracelet/x/termios` is pinned at `v0.1.1`.
- `github.com/charmbracelet/x/windows` is pinned at `v0.2.2`.
- `github.com/clipperhouse/displaywidth` is pinned at `v0.11.0`.
- `github.com/clipperhouse/uax29/v2` is pinned at `v2.7.0`.
- `github.com/lucasb-eyer/go-colorful` is pinned at `v1.4.1`.
- `github.com/mattn/go-runewidth` is pinned at `v0.0.30`.
- `github.com/muesli/cancelreader` is pinned at `v0.2.2`.
- `github.com/rivo/uniseg` is pinned at `v0.4.7`.
- `github.com/xo/terminfo` is pinned at `v1.0.0`.
