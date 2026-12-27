#!/usr/bin/env bash
# Prepares the Avtofast server. Run by the deploy workflow on every deploy;
# every step checks before it acts, so running it again changes nothing.
#
#   swap · /opt/avtofast and its uploads · /opt/avtofast/.env (completed
#   around the hand-set bot token; secrets made here, never leaving the server) · nginx · one Let's Encrypt certificate
#   for all five hosts · static site folders for the admin panel and landing
#
# The Telegram bot token is set by hand in /opt/avtofast/.env; it is never
# stored in GitHub.
set -euo pipefail

APP_DIR=/opt/avtofast
DEPLOY_DIR=$APP_DIR/deploy
CERT_NAME=api.avtofast.uz
DOMAINS=(api.avtofast.uz app.avtofast.uz admin.avtofast.uz avtofast.uz www.avtofast.uz)
LE_EMAIL=${LE_EMAIL:-}

SUDO=""
[ "$(id -u)" -ne 0 ] && SUDO="sudo"
ME=$(id -un)

log() { printf '==> %s\n' "$*"; }

# --- Swap: a 2 GB host needs room for spikes and image pulls ---------------
if ! $SUDO swapon --show | grep -q .; then
  log "Adding 2 GB swap"
  $SUDO fallocate -l 2G /swapfile
  $SUDO chmod 600 /swapfile
  $SUDO mkswap /swapfile >/dev/null
  $SUDO swapon /swapfile
  grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' | $SUDO tee -a /etc/fstab >/dev/null
fi

# --- App directory -----------------------------------------------------------
$SUDO mkdir -p "$APP_DIR/uploads/questions" "$APP_DIR/uploads/videos" "$APP_DIR/uploads/audios" "$APP_DIR/backups"
$SUDO chown "$ME" "$APP_DIR" "$APP_DIR/backups"
# The API runs as an unprivileged user inside its container and stores
# admin uploads here.
$SUDO chmod 777 "$APP_DIR/uploads" "$APP_DIR/uploads/questions" "$APP_DIR/uploads/videos" "$APP_DIR/uploads/audios"

# --- .env ---------------------------------------------------------------------
# The bot token is the one value set by hand (nano /opt/avtofast/.env). The
# rest is filled in here: keys missing from .env are taken from env.example,
# production values replace the example's, and the database password and
# JWT secret are generated on this server. A value someone set is kept.
ENV_FILE=$APP_DIR/.env
EXAMPLE=$DEPLOY_DIR/env.example
if [ ! -f "$ENV_FILE" ]; then
  log "Creating $ENV_FILE"
  install -m 600 /dev/null "$ENV_FILE"
fi
chmod 600 "$ENV_FILE"

current() { grep -m1 "^$1=" "$ENV_FILE" | cut -d= -f2- || true; }
example() { grep -m1 "^$1=" "$EXAMPLE" | cut -d= -f2- || true; }
set_env() { # key value: replace the line, or add it
  local key=$1 value=$2 escaped
  if grep -q "^${key}=" "$ENV_FILE"; then
    escaped=$(printf '%s' "$value" | sed -e 's/[\/&|]/\\&/g')
    sed -i "s|^${key}=.*|${key}=${escaped}|" "$ENV_FILE"
  else
    printf '%s=%s\n' "$key" "$value" >>"$ENV_FILE"
  fi
}
# ensure key value: set it unless someone chose a value of their own.
ensure() {
  local now
  now=$(current "$1")
  if [ -z "$now" ] || [ "$now" = "$(example "$1")" ]; then set_env "$1" "$2"; fi
}

while IFS= read -r line; do
  case $line in '' | '#'*) continue ;; esac
  key=${line%%=*}
  grep -q "^${key}=" "$ENV_FILE" || printf '%s\n' "$line" >>"$ENV_FILE"
done <"$EXAMPLE"

ensure APP_ENV production
ensure API_BASE_URL https://api.avtofast.uz/v1
ensure WEBAPP_URL https://app.avtofast.uz
ensure JWT_ISSUER https://api.avtofast.uz/auth
ensure EXAM_QUESTION_COUNT 20
ensure EXAM_DURATION_SEC 1500
ensure EXAM_PASS_COUNT 18
for key in ED25519_PRIVATE_KEY ED25519_PUBLIC_KEY; do
  if [ "$(current $key)" = "$(example $key)" ]; then set_env $key ""; fi
done
[ -n "$(current JWT_SECRET)" ] || set_env JWT_SECRET "$(openssl rand -hex 32)"

# The database user and password take effect only when its volume is first
# created; after that they must not change.
docker info >/dev/null 2>&1 && D=docker || D="$SUDO docker"
if ! $D volume inspect avtofast_pgdata >/dev/null 2>&1; then
  ensure POSTGRES_USER avtofast
  ensure POSTGRES_DB avtofast
  ensure POSTGRES_PASSWORD "$(openssl rand -hex 24)"
elif [ -z "$(current POSTGRES_PASSWORD)" ]; then
  echo "ERROR: POSTGRES_PASSWORD is empty in $ENV_FILE but the database already exists." >&2
  exit 1
fi

if [ -z "$(current TELEGRAM_BOT_TOKEN)" ]; then
  echo "ERROR: TELEGRAM_BOT_TOKEN is not set. Set it once on the server, then run the deploy again:" >&2
  echo "    nano $ENV_FILE      # TELEGRAM_BOT_TOKEN=<token from @BotFather>" >&2
  exit 1
fi

# --- Static site folders (filled by the admin and landing workflows) ---------
for dir in /var/www/avtofast-admin /var/www/avtofast-landing /var/www/certbot; do
  $SUDO mkdir -p "$dir"
done
$SUDO chown "$ME" /var/www/avtofast-admin /var/www/avtofast-landing

# --- nginx and the certificate ----------------------------------------------
if ! command -v nginx >/dev/null; then
  log "Installing nginx"
  $SUDO apt-get update -qq
  $SUDO DEBIAN_FRONTEND=noninteractive apt-get install -y -qq nginx >/dev/null
fi
if ! command -v certbot >/dev/null; then
  log "Installing certbot"
  $SUDO apt-get update -qq
  $SUDO DEBIAN_FRONTEND=noninteractive apt-get install -y -qq certbot >/dev/null
fi
$SUDO rm -f /etc/nginx/sites-enabled/default

# Only root can look into live/: asked as anyone else, the certificate always
# seems missing, and the working nginx configuration would be replaced.
if ! $SUDO test -f "/etc/letsencrypt/live/$CERT_NAME/fullchain.pem"; then
  log "No certificate yet: serving the ACME challenge over plain HTTP"
  $SUDO tee /etc/nginx/sites-available/avtofast >/dev/null <<EOF
server {
    listen 80;
    server_name ${DOMAINS[*]};
    location /.well-known/acme-challenge/ { root /var/www/certbot; }
    location / { return 404; }
}
EOF
  $SUDO ln -sf /etc/nginx/sites-available/avtofast /etc/nginx/sites-enabled/avtofast
  $SUDO nginx -t
  $SUDO systemctl enable --now nginx >/dev/null 2>&1 || true
  $SUDO systemctl reload nginx

  log "Requesting the certificate for ${DOMAINS[*]}"
  args=(certonly --webroot -w /var/www/certbot --cert-name "$CERT_NAME" --non-interactive --agree-tos)
  for d in "${DOMAINS[@]}"; do args+=(-d "$d"); done
  if [ -n "$LE_EMAIL" ]; then args+=(-m "$LE_EMAIL"); else args+=(--register-unsafely-without-email); fi
  $SUDO certbot "${args[@]}"
fi

# Renewals reload nginx so it serves the new certificate.
$SUDO mkdir -p /etc/letsencrypt/renewal-hooks/deploy
$SUDO tee /etc/letsencrypt/renewal-hooks/deploy/reload-nginx.sh >/dev/null <<'EOF'
#!/bin/sh
systemctl reload nginx
EOF
$SUDO chmod +x /etc/letsencrypt/renewal-hooks/deploy/reload-nginx.sh

if ! cmp -s "$DEPLOY_DIR/nginx.conf" /etc/nginx/sites-available/avtofast; then
  log "Installing the nginx configuration"
  $SUDO cp "$DEPLOY_DIR/nginx.conf" /etc/nginx/sites-available/avtofast
  $SUDO ln -sf /etc/nginx/sites-available/avtofast /etc/nginx/sites-enabled/avtofast
  $SUDO nginx -t
  $SUDO systemctl reload nginx
fi

log "Server ready"
