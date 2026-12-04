# OpenPencil in LGTM Studio

LGTM Studio builds the OpenPencil browser editor from [the upstream source](https://github.com/open-pencil/open-pencil) at commit `cb717376a6252b0387f95d1e8bf33a0b196eb9bf`, version 0.17.0-beta.2. OpenPencil is developed by Danila Poyarkov and the OpenPencil contributors. The unchanged [Massachusetts Institute of Technology (MIT) licence](LICENSE) comes from that commit. Its Secure Hash Algorithm 256-bit digest is `38ac54d3b48ccb6b3c0044b37bec1d75c21c3dc38b34a5a8c52a3cea34ba514b`.

[The deployed editor recipe](../../deploy/editor.Dockerfile) builds the pinned public packages, then applies [the integration patches](../../deploy/editor/install.mjs) to the browser source. The recipe also disables OpenPencil Cloud and feedback.

## The browser patches

- `src/views/WorkspaceView.vue` suppresses the first-run artificial intelligence welcome dialog. The installer removes `.github/FUNDING.yml` to suppress the delayed donation prompt.
- `src/views/WorkspaceView.vue` skips desktop bridge startup in the embedded browser. `src/app/automation/mcp/spawn.ts` also skips its health request. The bridge uses the Model Context Protocol.
- `src/app/editor/fonts/index.ts` defaults online providers to off. `src/app/editor/fonts/browser-fetch.ts` blocks fetches to external font hosts. The editor serves the bundled fonts and stand-ins from the image.
- `src/app/shell/menu/files.ts` and `src/app/document/io/source/actions.ts` connect the editor's Open and Save operations to [the checkout binding](../../deploy/editor/lgtm-design-file.ts). The binding saves against the file version the editor opened.

## Licences and build records

The deployed image keeps the upstream licence, the generated dependency notices, the bundled font licences and the distribution checksums in `/usr/share/lgtm-editor-provenance`. [BUILD.md](BUILD.md) records the earlier plain pinned build and its source archive, source manifest, output and image identity. [Its frozen recipe](Dockerfile.editor) is retained with that record.
