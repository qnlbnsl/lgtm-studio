# LGTM Studio's design folder

The working website lives in [the frontend](../src/client/ui/README.md).
Studio removed the sample server on 2026-12-23, so an interactive screen needs a running server.
The [desktop launch screen](../src/client/electron/launch/index.html) lives with the desktop.
On 2026-12-21, Studio retired the standalone screen prototypes.
The earlier prototypes and their review notes remain in Git history at `05f8f4f57`.

## What is in this folder

| Path | What it holds |
|---|---|
| `DESIGN.md` | The design contract describes the colours, type, density and screen rules. |
| `tokens.css` | The approved tokens define light and dark modes. |
| `fonts/` | The links point to Inter and JetBrains Mono in `third_party/`. |
| [`import-interface.fig`](import-interface.fig) | This is the registered drawing. Choose an area in the Pages list and a screen in the Layers list. Each section places that screen's states side by side. |
| `lgtm.fig` | This is the earlier drawing. |
| `builds/` | These notes and screenshots record design reviews. |

For a smaller file, [export one copy per area](../third_party/open-pencil/README.md#opening-a-smaller-copy-of-an-import).
The searchable index connects states in different files.
Save shared changes in the registered drawing.

## Where the visual directions came from

The UI plugin's local design catalog was queried for a cool, dense agent workspace, a
bright botanical team workspace, and a warm, focused workspace. All three palettes were
custom explorations. Harbor used layered blue surfaces. Field used green-tinted light
surfaces. Dusk used layered plum surfaces with a peach action colour.

The owner selected Field as light mode and Dusk as dark mode on 2026-11-05. `DESIGN.md`
records the palette decision, and `tokens.css` holds the approved tokens.
