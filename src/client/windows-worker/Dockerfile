# Export this image as a root filesystem, never as a running service.
# The build context contains the same Linux client as the desktop release.
FROM debian:trixie-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    bubblewrap ca-certificates git openssh-client curl xz-utils tar unzip \
    nodejs npm golang-go python3 make gcc libc6-dev passt iproute2 procps && \
    bwrap --help | grep -q -- '--ro-bind-fd' && \
    useradd --create-home --home-dir /var/lib/lgtm-worker --shell /bin/bash lgtm && \
    chmod 0700 /var/lib/lgtm-worker && \
    printf '%s\n' '[automount]' 'enabled=false' 'mountFsTab=false' \
      '[interop]' 'enabled=false' 'appendWindowsPath=false' \
      '[user]' 'default=lgtm' > /etc/wsl.conf && \
    apt-get clean && rm -rf /var/lib/apt/lists/*
COPY --chmod=0755 lgtm-client-linux-amd64 /usr/local/bin/lgtm-client
RUN /usr/local/bin/lgtm-client version
