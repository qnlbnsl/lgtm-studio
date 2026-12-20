# Playwright's pinned 1.63.0 image, also used by the editor build.
FROM mcr.microsoft.com/playwright@sha256:bc6ab0d6d44ff4826e4cb8c1e6d801e185bfc42bb0753f8e2a30efc70db054c7
WORKDIR /opt/studio
COPY package*.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY browser.mjs scheduling.mjs ./
USER pwuser
ENV HOME=/tmp
CMD ["node","browser.mjs"]
