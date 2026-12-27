#!/bin/sh
# Installs nginx (ports 80, 443) and Apache (8080) as each distribution does it, and Tomcat (8081) from its maker, with websites of every kind.
set -eu
if command -v apt-get >/dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q; apt-get install -qy --no-install-recommends nginx apache2 openssl procps default-jre-headless
  nginx=/etc/nginx/sites-enabled/test; apache=/etc/apache2/sites-enabled/test.conf; ports=/etc/apache2/ports.conf
  rm -f /etc/nginx/sites-enabled/default /etc/apache2/sites-enabled/000-default.conf
elif command -v apk >/dev/null; then
  apk add nginx apache2 openssl openjdk21-jre-headless
  nginx=/etc/nginx/http.d/test.conf; apache=/etc/apache2/conf.d/test.conf; ports=/etc/apache2/httpd.conf
  rm -f /etc/nginx/http.d/default.conf
elif command -v dnf >/dev/null; then
  dnf install -qy nginx httpd openssl java-21-openjdk-headless procps-ng tar gzip findutils
  nginx=/etc/nginx/conf.d/test.conf; apache=/etc/httpd/conf.d/test.conf; ports=/etc/httpd/conf/httpd.conf
else
  zypper -nq install nginx apache2 openssl java-21-openjdk-headless procps tar gzip findutils
  nginx=/etc/nginx/conf.d/test.conf; apache=/etc/apache2/vhosts.d/test.conf; ports=/etc/apache2/listen.conf
fi
sed -i 's/^\([[:space:]]*Listen\) 80$/\1 8080/' "$ports"
mkdir -p /srv/www/static /srv/www/private /srv/www/cgi /etc/ssl/test
tar -xzf /wordpress.tar.gz -C /srv/www && rm /wordpress.tar.gz
[ -d /srv/www/wordpress ] || mv /srv/www/WordPress-* /srv/www/wordpress
cp -a /srv/www/wordpress /srv/www/static/blog
echo '<!doctype html><title>x</title>' > /srv/www/static/index.html
echo '<?php phpinfo();' > /srv/www/private/index.php
printf '#!/bin/sh\n' > /srv/www/cgi/run.cgi
chmod 700 /srv/www/private
openssl req -x509 -newkey rsa:2048 -nodes -days 20 -subj '/O=Example/CN=shop.example.com' -addext 'subjectAltName=DNS:shop.example.com' -keyout /etc/ssl/test/shop.key -out /etc/ssl/test/shop.pem
chmod 600 /etc/ssl/test/shop.pem /etc/ssl/test/shop.key
cat > "$nginx" <<'CONF'
server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    server_name shop.example.com
                www.shop.example.com;
    root /srv/www/wordpress;
    ssl_certificate /etc/ssl/test/shop.pem;
    ssl_certificate_key /etc/ssl/test/shop.key;
    location ~ \.php$ { fastcgi_pass 127.0.0.1:9000; }
}
server {
    listen 80;
    server_name app.example.com;
    location / { proxy_pass http://127.0.0.1:3000; }
}
CONF
cat > "$apache" <<'CONF'
<VirtualHost *:8080>
    ServerName static.example.com
    DocumentRoot /srv/www/static
</VirtualHost>
<VirtualHost *:8080>
    ServerName private.example.com
    DocumentRoot "/srv/www/private"
</VirtualHost>
<VirtualHost *:8080>
    ServerName cgi.example.com
    DocumentRoot /srv/www/cgi
</VirtualHost>
<VirtualHost *:8080>
    ServerName old.example.com
    Redirect permanent / https://shop.example.com/
</VirtualHost>
CONF
tar -xzf /tomcat.tar.gz -C /opt && rm /tomcat.tar.gz
sed -i 's/port="8080"/port="8081"/' /opt/apache-tomcat-*/conf/server.xml
nginx -t
