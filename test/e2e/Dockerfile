# Runs the panel as root against a real stack. Only ever use it as a container.
FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go vet ./... && go test ./... && CGO_ENABLED=0 go build -o /gopanel ./cmd/gopanel

FROM debian:bookworm
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
    systemd systemd-sysv nginx php-fpm mariadb-server cron \
    certbot python3-certbot-nginx openssl \
    chromium nodejs npm fonts-inter fonts-noto-color-emoji ca-certificates
WORKDIR /e2e
RUN npm init -y >/dev/null && npm install --no-audit --no-fund puppeteer-core@23 jsqr@1.4.0 pngjs@7
COPY --from=build /gopanel /usr/local/bin/gopanel
COPY test/e2e/run.sh test/e2e/panel.js ./
# Boots systemd; the test itself is started with docker exec.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
