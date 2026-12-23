# syntax=docker/dockerfile:1
# The web server of the stack. It terminates HTTPS and passes the service's routes on with the
# rules of deploy/Caddyfile, as an ordinary user. It holds no website, because the desktop carries
# the interface. Build it from the repository root:
#   docker build -f deploy/web.Dockerfile -t lgtm-web:local .
# The allow-list next to this file keeps the state folder and every other path out of the build.

FROM caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 AS runtime
COPY deploy/Caddyfile /etc/caddy/Caddyfile
COPY deploy/web-start.sh /usr/local/bin/web-start.sh
USER 10003:10003
ENV XDG_DATA_HOME=/tmp XDG_CONFIG_HOME=/tmp
CMD ["/bin/sh", "/usr/local/bin/web-start.sh"]
