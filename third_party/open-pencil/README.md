# OpenPencil in LGTM Studio

LGTM Studio builds the OpenPencil browser editor from [the upstream source](https://github.com/open-pencil/open-pencil) at commit `cb717376a6252b0387f95d1e8bf33a0b196eb9bf`, version 0.17.0-beta.2. OpenPencil is developed by Danila Poyarkov and the OpenPencil contributors. The unchanged [Massachusetts Institute of Technology (MIT) licence](LICENSE) comes from that commit. Its Secure Hash Algorithm 256-bit digest is `38ac54d3b48ccb6b3c0044b37bec1d75c21c3dc38b34a5a8c52a3cea34ba514b`.

[The deployed editor recipe](../../deploy/editor.Dockerfile) applies [the integration patches](../../deploy/editor/install.mjs) to the pinned source, then builds the public packages and the browser editor, so the patches to the packages are built in. The recipe also disables OpenPencil Cloud and feedback.

## The browser patches

- `src/views/WorkspaceView.vue` suppresses the first-run artificial intelligence welcome dialog. The installer removes `.github/FUNDING.yml` to suppress the delayed donation prompt.
- `src/views/WorkspaceView.vue` skips desktop bridge startup in the embedded browser. `src/app/automation/mcp/spawn.ts` also skips its health request. The bridge uses the Model Context Protocol.
- `src/app/editor/fonts/index.ts` defaults online providers to off. `src/app/editor/fonts/browser-fetch.ts` blocks fetches to external font hosts. The editor serves the bundled fonts and stand-ins from the image.
- `src/app/shell/menu/files.ts` and `src/app/document/io/source/actions.ts` connect the editor's Open and Save operations to [the checkout binding](../../deploy/editor/lgtm-design-file.ts). The binding saves against the file version the editor opened.
- Prototype links are LGTM Studio's own code, written against OpenPencil's interfaces and applied before the packages are built, since the tools and the command line run from the built packages. The installer copies [the link model](../../deploy/editor/prototype.ts) to `packages/scene-graph/src/prototype.ts` and exports it from the package, so the tools, the saving step and the copying of layers share one model. A link is an entry in a layer's raw `prototypeInteractions` field, in the form Figma writes, so unknown fields of an entry are kept and a link made in Figma shows here. The flow start is the raw `prototypeStartingPoint` of a top-level frame, which `packages/fig/src/node-change/convert.ts` now reads from a file into the raw fields too.
- [The four prototype tools](../../deploy/editor/prototype-tools.ts) are copied to `packages/core/src/tools/prototype.ts` and listed in `packages/core/src/tools/registry/extended.ts`. They are `set_prototype_link`, `remove_prototype_link`, `list_prototype_links` and `set_flow_start`. The editor's tool adapter in LGTM Studio offers them like any other tool.
- `packages/fig/src/node-change/export/node.ts` calls [the saving step](../../deploy/editor/prototype-export.ts), copied to `packages/fig/src/node-change/export/prototype.ts`. It replaces each link's destination, including those inside conditional actions, with the identifier the destination layer is saved under, since a layer made in the editor gets its identifier only when saved.
- `packages/scene-graph/src/transfer/copied.ts` gives a copied layer new link identifiers and sends a link to a layer copied with it to the copy. `packages/fig/src/instance-overrides/materialize-instance.ts` keeps the links of a layer read from an instance's records. A layer inside an instance cannot hold a link, since the file format keeps none for it.
- `packages/core/src/canvas/renderer/overlay-pass.ts` draws [a connector](../../deploy/editor/prototype-overlay.ts), copied to `packages/core/src/canvas/overlays/prototype-links.ts`, from each selected layer to the frame its link opens.

## Licences and build records

The deployed image keeps the upstream licence, the generated dependency notices, the bundled font licences and the distribution checksums in `/usr/share/lgtm-editor-provenance`. [BUILD.md](BUILD.md) records the earlier plain pinned build and its source archive, source manifest, output and image identity. [Its frozen recipe](Dockerfile.editor) is retained with that record.
