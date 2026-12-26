# OpenPencil's web editor, the stack's service "editor" (stage 2, part 9, sprint H).
# This recipe is LGTM Studio's own. It follows third_party/open-pencil/Dockerfile.editor, the frozen
# recipe of the build that third_party/open-pencil/BUILD.md records, with these changes:
#   - The source is the named build context "openpencil", OpenPencil's repository at the pinned
#     commit cb717376a6252b0387f95d1e8bf33a0b196eb9bf. deploy/compose.yaml names it.
#   - The source-file manifest of the frozen build is not in this repository, so this recipe checks
#     the pinned lock files and the licence instead, as the frozen recipe also does.
#   - The final stage serves the editor with its own Caddy configuration on port 8080, as a user
#     without privileges, with no administration endpoint.
#   - The integration connects OpenPencil's web document to the frame's guarded checkout save.
# The build context is third_party/open-pencil, which holds the unchanged upstream licence.
# OpenPencil is licensed under the MIT License; the image keeps that licence, the generated notices
# of its dependencies and the font licences in /usr/share/lgtm-editor-provenance.
FROM docker.io/oven/bun@sha256:3f23864d3e8c923975c61971cabe67ee3d5a728f1e25a559256b95af719a3478 AS bun
FROM mcr.microsoft.com/playwright@sha256:bc6ab0d6d44ff4826e4cb8c1e6d801e185bfc42bb0753f8e2a30efc70db054c7 AS build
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
RUN cmp /tmp/vendored-LICENSE LICENSE \
    && printf '%s  bun.lock\n%s  Cargo.lock\n%s  LICENSE\n' \
      463f8d35a926e9230ab832c248f250934f6b2e01924fd1e0ba74483c399077f0 \
      d9ee81a697a889e0aa0009f2ae33ca8af9542660a7ebf30c0a7da4e32f457229 \
      38ac54d3b48ccb6b3c0044b37bec1d75c21c3dc38b34a5a8c52a3cea34ba514b \
      > /tmp/upstream-inputs.sha256 \
    && sha256sum --check /tmp/upstream-inputs.sha256 \
    && test "$(bun --version)" = 1.4.4 \
    && bun install --frozen-lockfile --ignore-scripts
# The integration patches go in before the packages are built, since some of them change package
# source that the tools and the command line run from the built output.
COPY --from=integration . /tmp/lgtm-editor
RUN bun /tmp/lgtm-editor/install.mjs
# This is upstream's public-package build graph. It compiles packages and starts no service.
RUN bun run build:packages && sha256sum --check /tmp/upstream-inputs.sha256
COPY --from=openpencil_adapter adapter.mjs editor.mjs fonts.mjs ui-import.mjs ui-fonts.mjs ui-render.mjs ui-spec.mjs ui-verify.mjs jsx.mjs /src/packages/mcp/
RUN mkdir /tmp/editor-tools-runtime \
    && tar --exclude=node_modules -cf - package.json bun.lock Cargo.lock LICENSE packages tools vite patches \
       | tar -xf - -C /tmp/editor-tools-runtime \
    && cd /tmp/editor-tools-runtime \
    && bun install --frozen-lockfile --ignore-scripts --production \
       --filter @open-pencil/cli --filter @open-pencil/mcp \
    && sha256sum --check /tmp/upstream-inputs.sha256 \
    && bun packages/mcp/editor.mjs --verify \
    && sha256sum packages/mcp/adapter.mjs packages/mcp/editor.mjs packages/mcp/fonts.mjs packages/mcp/ui-*.mjs packages/mcp/jsx.mjs packages/cli/dist/index.mjs \
       > /tmp/editor-tools.sha256
# Vite generates brand assets and the demo document, which Playwright's Chromium draws with a
# loopback server inside the build container.
RUN bunx vite build && sha256sum --check /tmp/upstream-inputs.sha256 \
    && test -s dist/THIRD-PARTY-NOTICES.md \
    && mkdir -p /tmp/editor-provenance/font-licences \
    && cp LICENSE /tmp/editor-provenance/OpenPencil-LICENSE \
    && cp packages/core/assets/*-OFL.txt /tmp/editor-provenance/font-licences/ \
    && cp /tmp/upstream-inputs.sha256 /tmp/rustup-bootstrap.sha256 /tmp/rustup-init.sha256 /tmp/build-os-packages.txt /tmp/editor-provenance/ \
    && cp /tmp/editor-tools.sha256 /tmp/editor-provenance/ \
    && bun --version > /tmp/editor-provenance/bun-version.txt \
    && rustc --version > /tmp/editor-provenance/rustc-version.txt \
    && find dist -type f -print0 | sort -z | xargs -0 sha256sum > /tmp/editor-provenance/distribution.sha256 \
    && printf '%s\n' '{"upstream":"https://github.com/open-pencil/open-pencil","commit":"cb717376a6252b0387f95d1e8bf33a0b196eb9bf"}' > /tmp/editor-provenance/source.json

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
      org.opencontainers.image.revision="cb717376a6252b0387f95d1e8bf33a0b196eb9bf"
ENTRYPOINT ["/usr/local/bin/bun", "/src/packages/mcp/editor.mjs"]
