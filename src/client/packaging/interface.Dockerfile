# syntax=docker/dockerfile:1
# Builds the interface that the desktop carries. The server address "/" makes the page call the
# address it loads from, where the desktop passes the service's routes on. Run interface.sh.
# The allow-list next to this file keeps the state folder and every other path out of the build.

FROM node:26.13.0-alpine@sha256:8996bb5821d62a8fd9bb27c1cb07462f3fdce6e47d640c6a881ead0b064ce216 AS build
# Node 26 ships without Corepack, so pnpm is installed with npm, at the version of package.json.
RUN npm install --global pnpm@12.16.1
WORKDIR /repo
COPY . /repo
RUN --mount=type=cache,target=/pnpm/store \
    pnpm install --frozen-lockfile --store-dir /pnpm/store --filter @lgtm/ui...
RUN VITE_LGTM_SERVER=/ pnpm --filter @lgtm/ui build

FROM scratch
COPY --from=build /repo/src/client/ui/dist /
