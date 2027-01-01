# OpenPencil's web editor, the stack's service "editor" (stage 2, part 9, sprint H).
# This recipe is LGTM Studio's own. It follows third_party/open-pencil/Dockerfile.editor, the frozen
# recipe of the build that third_party/open-pencil/BUILD.md records, with these changes:
#   - The source is the named build context "openpencil", OpenPencil's repository at the pinned
#     0.19.0 commit 67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294. deploy/compose.yaml names it.
#   - The source-file manifest of the frozen build is not in this repository, so this recipe checks
#     the pinned lock files and the licence instead, as the frozen recipe also does.
#   - The final stage serves the editor with its own Caddy configuration on port 8080, as a user
#     without privileges, with no administration endpoint.
#   - The integration connects OpenPencil's web document to the frame's guarded checkout save.
# The build context is third_party/open-pencil, which holds the unchanged upstream licence.
# OpenPencil is licensed under the MIT License; the image keeps that licence, the generated notices
# of its dependencies and the font licences in /usr/share/lgtm-editor-provenance.
FROM docker.io/oven/bun@sha256:01967713f1169462f5d7a800801b3371a1061262bb44b9425a9049cee5d8eed8 AS bun
FROM mcr.microsoft.com/playwright@sha256:eff16c30e6f3f4af0a03fa4b706120d5e9b0891c344a27d64559aff5900a4a27 AS build
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
RUN ln -s /usr/local/bin/bun /usr/local/bin/bunx
ENV PATH=/root/.cargo/bin:$PATH \
    CARGO_BUILD_JOBS=4 \
    RAYON_NUM_THREADS=4 \
    RUSTUP_IO_THREADS=4 \
    PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 \
    VITE_OPENPENCIL_CLOUD=off \
    VITE_OPENPENCIL_FEEDBACK=off
# The versioned rustup bootstrap is checked against its official checksum.
RUN apt-get update && apt-get install --yes --no-install-recommends build-essential curl ca-certificates \
    && dpkg-query -W > /tmp/build-os-packages.txt \
    && rm -rf /var/lib/apt/lists/*
RUN curl --fail --location --proto '=https' --tlsv1.2 --max-time 120 \
      https://static.rust-lang.org/rustup/archive/1.28.2/x86_64-unknown-linux-gnu/rustup-init -o /tmp/rustup-init \
    && curl --fail --location --proto '=https' --tlsv1.2 --max-time 120 \
      https://static.rust-lang.org/rustup/archive/1.28.2/x86_64-unknown-linux-gnu/rustup-init.sha256 -o /tmp/rustup-init.sha256 \
    && read expected remainder < /tmp/rustup-init.sha256 \
    && printf '%s  /tmp/rustup-init\n' "$expected" | sha256sum --check - \
    && sha256sum /tmp/rustup-init > /tmp/rustup-bootstrap.sha256 \
    && chmod 0755 /tmp/rustup-init \
    && /tmp/rustup-init -y --profile minimal --default-toolchain none \
    && rustup toolchain install 1.98.1 --profile minimal --component clippy --component rustfmt --target wasm32-unknown-unknown
WORKDIR /src
COPY --from=openpencil . /src
# The licence of the pinned source must be the one that this repository keeps beside the recipe.
COPY LICENSE /tmp/vendored-LICENSE
# Fetch the checksum-verified CanvasKit and Taffy releases explicitly with install scripts off.
# The base image provides browser libraries. The lockfile selects a newer Chromium shell.
RUN cmp /tmp/vendored-LICENSE LICENSE \
    && printf '%s  bun.lock\n%s  Cargo.lock\n%s  LICENSE\n' \
      ab8e39cfe5217cec715957616f382235af130c36ce0a9b8d9f1823431bdb932e \
      2a057eee67ab398e3481468c8c4187bdfb49ffdfc1d549ac6bd3673d6023190b \
      38ac54d3b48ccb6b3c0044b37bec1d75c21c3dc38b34a5a8c52a3cea34ba514b \
      > /tmp/upstream-inputs.sha256 \
    && sha256sum --check /tmp/upstream-inputs.sha256 \
    && test "$(bun --version)" = 1.5.0 \
    && bun install --frozen-lockfile --ignore-scripts \
    && bun tools/release/fork-releases/src/cli.ts fetch \
    && ./node_modules/.bin/playwright install chromium --only-shell
# The integration patches go in before the packages are built, since some of them change package
# source that the tools and the command line run from the built output.
COPY --from=integration . /tmp/lgtm-editor
RUN bun /tmp/lgtm-editor/install.mjs
# This is upstream's public-package build graph. It compiles packages and starts no service.
RUN bun run build:packages && sha256sum --check /tmp/upstream-inputs.sha256
# Run the offline collaboration check where the upstream workspace dependencies resolve.
RUN cp /tmp/lgtm-editor/tests/shared-document.mjs ./lgtm-shared-document.mjs \
    && bun ./lgtm-shared-document.mjs
COPY --from=openpencil_adapter adapter.mjs drawings.mjs editor.mjs fonts.mjs ui-check.mjs ui-import.mjs ui-layout.mjs ui-fonts.mjs ui-open.mjs ui-open-verify.mjs ui-write.mjs ui-write-verify.mjs ui-read-index.mjs ui-read.mjs ui-read-verify.mjs ui-records.mjs ui-render.mjs ui-spec.mjs ui-verify.mjs jsx.mjs /src/packages/mcp/
RUN --network=none mkdir /tmp/editor-tools-runtime \
    && tar --exclude=node_modules -cf - package.json bun.lock Cargo.lock LICENSE packages tools vite patches \
       | tar -xf - -C /tmp/editor-tools-runtime \
    && cd /tmp/editor-tools-runtime \
    && bun install --backend=copyfile --frozen-lockfile --ignore-scripts --production \
       --filter @open-pencil/cli --filter @open-pencil/mcp \
    && sha256sum --check /tmp/upstream-inputs.sha256 \
    && bun packages/mcp/editor.mjs --verify \
    && sha256sum packages/mcp/adapter.mjs packages/mcp/drawings.mjs packages/mcp/editor.mjs packages/mcp/fonts.mjs packages/mcp/ui-*.mjs packages/mcp/jsx.mjs packages/cli/dist/index.mjs \
       > /tmp/editor-tools.sha256
# Vite generates brand assets and the demo document, which Playwright's Chromium draws with a
# loopback server inside the build container.
RUN bunx vite build && sha256sum --check /tmp/upstream-inputs.sha256 \
    && test -s dist/THIRD-PARTY-NOTICES.md \
    && mkdir -p /tmp/editor-provenance/font-licences \
    && cp LICENSE /tmp/editor-provenance/OpenPencil-LICENSE \
    && cp packages/core/assets/*-OFL.txt /tmp/editor-provenance/font-licences/ \
    && cp packages/canvaskit/release.json /tmp/editor-provenance/canvaskit.json \
    && cp packages/taffy/release.json /tmp/editor-provenance/taffy.json \
    && cp /tmp/upstream-inputs.sha256 /tmp/rustup-bootstrap.sha256 /tmp/rustup-init.sha256 /tmp/build-os-packages.txt /tmp/editor-provenance/ \
    && cp /tmp/editor-tools.sha256 /tmp/editor-provenance/ \
    && bun --version > /tmp/editor-provenance/bun-version.txt \
    && rustc --version > /tmp/editor-provenance/rustc-version.txt \
    && find dist -type f -print0 | sort -z | xargs -0 sha256sum > /tmp/editor-provenance/distribution.sha256 \
    && printf '%s\n' '{"upstream":"https://github.com/open-pencil/open-pencil","commit":"67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294"}' > /tmp/editor-provenance/source.json

# Ship the same tested bundle for every runner architecture.
FROM build AS worker-build
COPY --from=openpencil_adapter ui-worker.mjs ui-worker.test.mjs session.mjs room.mjs room.test.mjs tools.mjs markup.mjs session.test.mjs session-parity.mjs build-session.sh build-session.mjs /src/packages/mcp/
RUN --network=none node --test packages/mcp/room.test.mjs \
    && sh packages/mcp/build-session.sh /tmp/worker \
    && bun packages/mcp/session-parity.mjs /tmp/worker/openpencil-worker.mjs \
    && cd /tmp/worker \
    && tar --sort=name --mtime=@0 --owner=0 --group=0 -czf /tmp/worker.tar.gz *

FROM scratch AS worker-archive
COPY --from=worker-build /tmp/worker.tar.gz /worker.tar.gz

FROM build AS organizer-build
COPY --from=openpencil_adapter ui-organize.mjs ui-layout.mjs ui-area-export.mjs ui-area-export.test.mjs ui-catalog.mjs ui-organize.test.mjs ui-catalog.test.mjs build-session.sh build-session.mjs /src/packages/mcp/
RUN sh packages/mcp/build-session.sh /tmp/organizer organize

FROM scratch AS design-organizer
COPY --from=organizer-build /tmp/organizer/ /

FROM scratch AS design-worker
COPY --from=worker-build /tmp/worker/ /

FROM docker.io/library/caddy@sha256:d8c17a862962def15cde69863a3a463f25a2664942eafd7bdbf050e9c3116b83 AS caddy
FROM bun AS runtime
COPY --from=build /src/dist /srv/editor
COPY --from=build /tmp/editor-provenance /usr/share/lgtm-editor-provenance
COPY --from=build /tmp/editor-tools-runtime /src
# Caddy serves the web editor on port 8080. The headless adapter uses a separate internal port and
# works on one temporary document per call. Neither endpoint keeps state or accepts a checkout path.
RUN --mount=type=bind,from=caddy,source=/usr/bin/caddy,target=/tmp/caddy-source,ro \
    cp /tmp/caddy-source /usr/bin/caddy && mkdir -p /etc/caddy \
    && printf '%s\n' '{"admin":{"disabled":true,"config":{"persist":false}},"storage":{"module":"file_system","root":"/tmp/caddy"},"apps":{"http":{"servers":{"editor":{"listen":[":8080"],"automatic_https":{"disable":true},"routes":[{"handle":[{"handler":"headers","response":{"set":{"X-Content-Type-Options":["nosniff"],"Referrer-Policy":["no-referrer"]}}},{"handler":"file_server","root":"/srv/editor","index_names":["index.html"]}]}]}}}}}' \
      > /etc/caddy/editor.json
ENV XDG_CONFIG_HOME=/tmp/caddy-config XDG_DATA_HOME=/tmp/caddy-data
USER 10004:10004
EXPOSE 8080 8081
LABEL org.opencontainers.image.source="https://github.com/open-pencil/open-pencil" \
      org.opencontainers.image.revision="67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294"
ENTRYPOINT ["/usr/local/bin/bun", "/src/packages/mcp/editor.mjs"]
