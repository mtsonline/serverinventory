#!/bin/sh
# Installs nginx (ports 80, 443) and Apache (8080) as each distribution does it, and Tomcat (8081) from its maker, with websites of every kind.
# Where the distribution has them, also Caddy (8090), HAProxy (8091), lighttpd (8092) and Traefik (8093).
set -eu
if command -v apt-get >/dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q; apt-get install -qy --no-install-recommends nginx apache2 openssl procps default-jre-headless caddy haproxy lighttpd
  nginx=/etc/nginx/sites-enabled/test; apache=/etc/apache2/sites-enabled/test.conf; ports=/etc/apache2/ports.conf
  rm -f /etc/nginx/sites-enabled/default /etc/apache2/sites-enabled/000-default.conf
elif command -v apk >/dev/null; then
  apk add nginx apache2 openssl openjdk21-jre-headless caddy haproxy lighttpd traefik
  nginx=/etc/nginx/http.d/test.conf; apache=/etc/apache2/conf.d/test.conf; ports=/etc/apache2/httpd.conf
  rm -f /etc/nginx/http.d/default.conf
elif command -v dnf >/dev/null; then
  dnf install -qy nginx httpd openssl java-21-openjdk-headless procps-ng tar gzip findutils haproxy
  nginx=/etc/nginx/conf.d/test.conf; apache=/etc/httpd/conf.d/test.conf; ports=/etc/httpd/conf/httpd.conf
else
  zypper -nq install nginx apache2 openssl java-21-openjdk-headless procps tar gzip findutils haproxy lighttpd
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
upstream pool {
    server 127.0.0.1:3000;
    server 127.0.0.1:3001;
}
server {
    listen 80;
    server_name pool.example.com;
    location / { proxy_pass http://pool; }
}
CONF
# a locked file in between, so the way with the rights of root is needed, too
cp /etc/ssl/test/shop.key /etc/nginx/test.key && chmod 600 /etc/nginx/test.key
# a group only root may read
hidden="$(dirname "$nginx")/hidden.conf"; [ "$(dirname "$nginx")" != /etc/nginx/sites-enabled ] || hidden=/etc/nginx/conf.d/hidden.conf
printf 'upstream hidden {\n    server 127.0.0.1:3000;\n    server 127.0.0.1:3002;\n}\n' > "$hidden"; chmod 600 "$hidden"
printf 'server {\n    listen 80;\n    server_name hidden.example.com;\n    location / { proxy_pass http://hidden; }\n}\n' >> "$nginx"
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
if command -v caddy >/dev/null; then
  mkdir -p /etc/caddy/sites
  printf '{\n\tauto_https off\n\tadmin off\n}\nimport sites/*\n' > /etc/caddy/Caddyfile
  printf 'http://caddy.example.com:8090 {\n\troot * /srv/www/static\n\tfile_server\n}\n' > /etc/caddy/sites/static
  caddy validate --config /etc/caddy/Caddyfile
fi
if command -v haproxy >/dev/null; then
  mkdir -p /etc/haproxy
  cat > /etc/haproxy/haproxy.cfg <<'CONF'
defaults
    mode http
    timeout connect 5s
    timeout client 5s
    timeout server 5s
frontend web
    bind *:8091
    acl app hdr(host) -i haproxy.example.com
    use_backend app if app
    default_backend rest
backend app
    server a 127.0.0.1:3000
backend rest
    server a 127.0.0.1:8080
CONF
  haproxy -c -f /etc/haproxy/haproxy.cfg
fi
if command -v lighttpd >/dev/null; then
  cat > /etc/lighttpd/lighttpd.conf <<'CONF'
var.base = "/srv/www"
server.port = 8092
server.document-root = var.base + "/static"
$HTTP["host"] =~ "^(www\.)?lighttpd\.example\.com$" {
    server.document-root = var.base + "/wordpress"
}
CONF
  lighttpd -tt -f /etc/lighttpd/lighttpd.conf
fi
if command -v traefik >/dev/null; then
  mkdir -p /etc/traefik/dynamic; rm -f /etc/traefik/traefik.*
  printf 'entryPoints:\n  web:\n    address: ":8093"\nproviders:\n  file:\n    directory: /etc/traefik/dynamic\n' > /etc/traefik/traefik.yml
  printf 'http:\n  routers:\n    app:\n      rule: Host(`traefik.example.com`)\n      service: app\n  services:\n    app:\n      loadBalancer:\n        servers:\n          - url: http://127.0.0.1:3000\n' > /etc/traefik/dynamic/app.yml
fi
nginx -t
