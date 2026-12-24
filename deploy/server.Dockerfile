# syntax=docker/dockerfile:1
# The server image. The stage build compiles the server. The stage runtime holds the server program
# alone, on a base image with no shell, and runs it as an ordinary user. It needs no source of the
# runner. Its tag is lgtm-server-only, because the stack accepts lgtm-server only with the runner
# files. The stage distribution adds the published runner files, which the server hands out to
# machines without a checkout (issue 1661). They come from the build context runner-artifacts, the
# image that deploy/runner.Dockerfile builds. From the repository root:
#   docker build --target runtime -f deploy/server.Dockerfile -t lgtm-server-only:local .
#   docker build --build-context runner-artifacts=docker-image://lgtm-runner-artifacts:local -f deploy/server.Dockerfile -t lgtm-server:local .
# The allow-list next to this file keeps the state folder and every other path out of the build.

FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o /out/lgtm-server ./src/server/cmd/lgtm-server

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS runtime
COPY --from=build /out/lgtm-server /usr/local/bin/lgtm-server
USER 10001:10001
# Running the image with no arguments starts the server.
ENTRYPOINT ["/usr/local/bin/lgtm-server"]

FROM runtime AS distribution
COPY --from=runner-artifacts / /usr/local/share/lgtm-runner/
ENV LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner
