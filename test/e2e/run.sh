#!/bin/sh
# Starts the panel inside the container, then runs a browser test: panel.js, or
# install.js when called with "install".
set -eu
if [ ! -f /.dockerenv ]; then
    echo "This changes nginx, cron and system files. Run it in the container only." >&2
    exit 1
fi
# systemd needs a moment before it answers at all
for _ in $(seq 60); do
    systemctl list-units >/dev/null 2>&1 && break
    sleep 1
done
systemctl is-system-running --wait || systemctl --failed --no-pager
mkdir -p /out
if [ "${1:-}" = install ]; then
    gopanel > /out/panel.log 2>&1 &
    exec node install.js
fi

systemctl is-active nginx php8.2-fpm mariadb cron

mkdir -p /out /var/www/blog /var/www/shop
echo '<h1>blog home</h1>' > /var/www/blog/index.html
echo '<?php echo "php says ", 6 * 7;' > /var/www/blog/info.php
echo '<h1>shop home</h1>' > /var/www/shop/index.html

# A config someone wrote by hand
cat > /etc/nginx/sites-enabled/shop <<'CONF'
server {
    listen 80;
    server_name shop.test;
    root /var/www/shop;
    gzip on;
}
CONF
# A site from GoPanel's first version, including a file that doesn't exist
cat > /etc/nginx/sites-enabled/legacy <<'CONF'
server {
    listen 80;
    server_name legacy.test;
    include /etc/nginx/conf.d/redirects.conf;
    root /var/www/shop;
}
CONF

gopanel > /out/panel.log 2>&1 &
exec node panel.js
