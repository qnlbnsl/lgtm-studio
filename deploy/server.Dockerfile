# syntax=docker/dockerfile:1
# The server image. The stage build compiles the server and the client programs. The stage runtime
# holds the server program and the files that it hands out to machines on a base image with no
# shell, and runs the server as an ordinary user. Build it from the repository root:
#   docker build --build-arg LGTM_BUILD_REVISION="$(git rev-parse --short=12 HEAD)" -f deploy/server.Dockerfile -t lgtm-server:local .
# The allow-list next to this file keeps the state folder and every other path out of the build.

FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
# The pinned Actions runner of each platform that the server hands out, from the release archives
# that deploy/act.sha256 pins for deploy/install-client.sh too (issue 1661).
COPY deploy/act.sha256 deploy/act.sha256
RUN mkdir -p /out/client /tmp/act && cd /tmp/act && \
    fetch() { \
        for attempt in 1 2 3; do \
            echo "Downloading $1 (attempt $attempt)" && \
            timeout 90 wget -q -T 45 -O "$1" "https://github.com/nektos/act/releases/download/$1" && return 0; \
        done; \
        return 1; \
    }; \
    for pair in Linux_x86_64:linux-amd64 Linux_arm64:linux-arm64 Darwin_arm64:darwin-arm64; do \
        pin=$(grep "/act_${pair%%:*}.tar.gz\$" /src/deploy/act.sha256) && path=${pin##* } && \
        mkdir -p "${path%/*}" && \
        fetch "$path" && \
        printf '%s\n' "$pin" | sha256sum -c - && \
        tar -xzOf "$path" act >"/out/client/lgtm-act-${pair#*:}" && \
        chmod 0755 "/out/client/lgtm-act-${pair#*:}" || exit 1; \
    done && rm -rf /tmp/act
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o /out/lgtm-server ./src/server/cmd/lgtm-server
# The server hands out the client program and its installer to machines without a checkout
# (issue 1661). Go builds the client for each platform that the installer names.
ARG LGTM_BUILD_REVISION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    for platform in linux/amd64 linux/arm64 darwin/arm64; do \
        CGO_ENABLED=0 GOOS=${platform%/*} GOARCH=${platform#*/} go build -trimpath -buildvcs=false \
            -ldflags="-s -w -X main.version=0.0.0-${LGTM_BUILD_REVISION}" \
            -o /out/client/lgtm-client-${platform%/*}-${platform#*/} ./src/runner/cmd/lgtm-client || exit 1; \
    done && \
    cp deploy/install-client.sh deploy/lgtm-client.service deploy/dev.lgtmstudio.client.plist /out/client/

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS runtime
COPY --from=build /out/lgtm-server /usr/local/bin/lgtm-server
COPY --from=build /out/client/ /usr/local/share/lgtm-client/
ENV LGTM_CLIENT_DOWNLOADS=/usr/local/share/lgtm-client
USER 10001:10001
# Running the image with no arguments starts the server.
ENTRYPOINT ["/usr/local/bin/lgtm-server"]
