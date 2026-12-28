# Runs the panel as root against a real stack. Only ever use it as a container.
FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go vet ./... && go test ./... && CGO_ENABLED=0 go build -o /gopanel ./cmd/gopanel

# A server with nothing on it yet but a browser to test with
FROM debian:bookworm AS fresh
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
    systemd systemd-sysv \
    chromium nodejs npm fonts-inter fonts-noto-color-emoji ca-certificates
WORKDIR /e2e
RUN npm init -y >/dev/null && npm install --no-audit --no-fund puppeteer-core@23 jsqr@1.4.0 pngjs@7
# Like a new server: no package lists, and services start when installed
RUN rm -rf /var/lib/apt/lists/* /usr/sbin/policy-rc.d
COPY --from=build /gopanel /usr/local/bin/gopanel
COPY test/e2e/run.sh test/e2e/*.js ./
# Boots systemd; the test itself is started with docker exec.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

# A server with the whole stack
FROM fresh AS stack
RUN apt-get update && apt-get install -y --no-install-recommends \
    nginx php-fpm mariadb-server cron \
    certbot python3-certbot-nginx openssl
