# syntax=docker/dockerfile:1
# The published runner files: the runner program and the pinned Actions runner of each platform, the
# installer, and the service files it fills in. The stage artifacts holds these files and nothing
# else. The server image copies them, and a release can publish them alone. From the repository root:
#   docker compose -f deploy/compose.yaml -f deploy/compose.build.yaml build runner-artifacts
# The allow-list next to this file keeps the server, the interface and the state folder out of the build.

FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
# The pinned Actions runner of each platform that a server hands out, from the release archives
# that deploy/act.sha256 pins for deploy/install-runner.sh too (issue 1661).
COPY deploy/act.sha256 deploy/act.sha256
RUN mkdir -p /out/runner /tmp/act && cd /tmp/act && \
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
        tar -xzOf "$path" act >"/out/runner/lgtm-act-${pair#*:}" && \
        chmod 0755 "/out/runner/lgtm-act-${pair#*:}" || exit 1; \
    done && rm -rf /tmp/act
COPY . .
COPY --from=design-worker /worker.tar.gz src/runner/internal/designsession/worker.tar.gz
# Go builds the runner for each platform that the installer names.
ARG LGTM_BUILD_REVISION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    for platform in linux/amd64 linux/arm64 darwin/arm64; do \
        CGO_ENABLED=0 GOOS=${platform%/*} GOARCH=${platform#*/} go build -tags openpencil -trimpath -buildvcs=false \
            -ldflags="-s -w -X main.version=0.0.0-${LGTM_BUILD_REVISION}" \
            -o /out/runner/lgtm-runner-${platform%/*}-${platform#*/} ./src/runner/cmd/lgtm-runner || exit 1; \
    done && \
    cp deploy/install-runner.sh deploy/lgtm-runner.service deploy/dev.lgtmstudio.runner.plist /out/runner/

FROM scratch AS artifacts
COPY --from=build /out/runner/ /
