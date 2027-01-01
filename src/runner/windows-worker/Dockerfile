# The build context holds the matching Linux runner, the pinned Node binary and its licence.
# Use the server's pinned certificate bundle to bootstrap HTTPS on Debian slim.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS certs
FROM debian:trixie-slim@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d
RUN --mount=type=bind,from=certs,source=/etc/ssl/certs/ca-certificates.crt,target=/tmp/ca.pem <<'BUILD'
set -eu
# Refresh the base digest and signed archive date together when updating the worker.
snapshot=20261211T000000Z
sources=/tmp/worker.list
keyring=/usr/share/keyrings/debian-archive-keyring.gpg
# The update and security indexes expire. Check their signed validity intervals
# at the pinned instant below instead of comparing them to the rebuild date.
cat >"$sources" <<SOURCES
deb [signed-by=$keyring] https://snapshot.debian.org/archive/debian/$snapshot/ trixie main
deb [signed-by=$keyring check-valid-until=no] https://snapshot.debian.org/archive/debian/$snapshot/ trixie-updates main
deb [signed-by=$keyring check-valid-until=no] https://snapshot.debian.org/archive/debian-security/$snapshot/ trixie-security main
SOURCES
apt_worker() {
    apt-get -o Dir::Etc::sourcelist="$sources" -o Dir::Etc::sourceparts=- \
        -o Acquire::https::CaInfo=/tmp/ca.pem "$@"
}
apt_worker update --error-on=any
lists=/var/lib/apt/lists
instant=$(date -u -d "${snapshot%T*}" +%s)
for suite in trixie-updates trixie-security; do
    set -- "$lists"/snapshot.debian.org_*_"$snapshot"_dists_"$suite"_InRelease
    test "$#" -eq 1 && test -s "$1" || exit 1
    issued=$(sed -n 's/^Date: //p' "$1")
    expires=$(sed -n 's/^Valid-Until: //p' "$1")
    test -n "$issued" && test -n "$expires" || exit 1
    test "$(date -u -d "$issued" +%s)" -le "$instant"
    test "$(date -u -d "$expires" +%s)" -gt "$instant"
done
DEBIAN_FRONTEND=noninteractive apt_worker install -y --no-install-recommends \
    bubblewrap ca-certificates git openssh-client curl xz-utils tar unzip \
    nodejs npm golang-go python3 make gcc libc6-dev passt iproute2 procps
DEBIAN_FRONTEND=noninteractive apt_worker install -y --no-install-recommends libasound2t64 libatk-bridge2.0-0t64 libatspi2.0-0t64 \
    libcups2t64 libdrm2 libgbm1 libnss3 libpango-1.0-0 libcairo2 libxcomposite1 libxdamage1 \
    libxfixes3 libxkbcommon0 libxrandr2 fonts-liberation
apt_worker clean
rm -f "$sources"
rm -rf /var/lib/apt/lists/*
BUILD
# The desktop and Linux guest share the release's tested Node runtime.
# Keep the system tools available for independent checkout builds.
COPY --chmod=0755 node /usr/local/bin/lgtm-ui/node
COPY --chmod=0644 Node-LICENSE /usr/local/bin/lgtm-ui/Node-LICENSE
RUN dir=/usr/local/bin/lgtm-ui && \
    npm install --prefix "$dir" --ignore-scripts --no-audit --no-fund --save-exact @playwright/test@1.64.1 && \
    PLAYWRIGHT_BROWSERS_PATH="$dir/browsers" "$dir/node" "$dir/node_modules/playwright/cli.js" install chromium
RUN bwrap --help | grep -q -- '--ro-bind-fd' && \
    useradd --create-home --home-dir /var/lib/lgtm-worker --shell /bin/bash lgtm && \
    chmod 0700 /var/lib/lgtm-worker && \
    printf '%s\n' '[automount]' 'enabled=false' 'mountFsTab=false' \
      '[interop]' 'enabled=false' 'appendWindowsPath=false' \
      '[user]' 'default=lgtm' > /etc/wsl.conf
COPY --chmod=0755 lgtm-runner-linux-amd64 /usr/local/bin/lgtm-runner
RUN /usr/local/bin/lgtm-runner version
