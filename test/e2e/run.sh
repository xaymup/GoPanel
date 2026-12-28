#!/bin/sh
# Starts the stack and the panel inside the container, then runs the browser test.
set -eu
if [ ! -f /.dockerenv ]; then
    echo "This changes nginx, cron and system files. Run it in the container only." >&2
    exit 1
fi
mkdir -p /out /run/php /var/www/blog /var/www/shop
echo '<h1>blog home</h1>' > /var/www/blog/index.html
echo '<?php echo "php says ", 6 * 7;' > /var/www/blog/info.php
echo '<h1>shop home</h1>' > /var/www/shop/index.html

php-fpm8.2
nginx
cron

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
