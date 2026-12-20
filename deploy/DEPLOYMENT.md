# AvtoFast Production Deployment Methodology

This guide explains the step-by-step deployment methodology for hosting the **AvtoFast** backend on an 8-core CPU / 8GB RAM / 100GB SSD production node at `api.avtofast.uz`.

---

## 1. Overview of the Deployment Pipeline

```
[Git Push to main]
       │
       ▼
[GitHub Actions CI] ───► Run Tests with Race Detector & Benchmarks
       │
       ▼
[Build Multi-stage Docker Image] ───► Push to GitHub Container Registry (ghcr.io)
       │
       ▼
[Deploy via SSH to api.avtofast.uz]
       │
       ├─► 1. Pull latest image from GHCR
       ├─► 2. Run Database Migrations (`bin/migrate -dir=up`)
       ├─► 3. Perform Zero-Downtime Rolling Update (`docker compose up -d --no-deps api`)
       ├─► 4. Health Check Verification (`GET /healthz`)
       └─► 5. Rollback on failure
```

---

## 2. Server Prerequisites (One-Time Setup)

### 2.1. DNS Configuration
Three hosts, all on the same server (use the EC2 **Elastic IP**, so the
address survives a stop/start):

| Host | Serves |
|---|---|
| `api.avtofast.uz` | Go API (`127.0.0.1:8080`) and `/medias` |
| `app.avtofast.uz` | learner Mini App, Next.js (`127.0.0.1:3000`) |
| `admin.avtofast.uz` | admin panel, static files in `/var/www/avtofast-admin` |
| `avtofast.uz`, `www` | landing page, static files in `/var/www/avtofast-landing` (`www` redirects) |

```
Type: A   Host: api    Value: <ELASTIC_IP>   TTL: 300
Type: A   Host: app    Value: <ELASTIC_IP>   TTL: 300
Type: A   Host: admin  Value: <ELASTIC_IP>   TTL: 300
Type: A   Host: @      Value: <ELASTIC_IP>   TTL: 300
Type: A   Host: www    Value: <ELASTIC_IP>   TTL: 300
```
Check before requesting certificates: `dig +short app.avtofast.uz` must print
the Elastic IP for all three.

### 2.2. Install Docker & Docker Compose
On your Ubuntu/Debian production node:
```bash
sudo apt-get update
sudo apt-get install -y ca-certificates curl gnupg
# Install Docker and Compose plugin
sudo install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/ubuntu/gpg | sudo gpg --dearmor -o /etc/apt/keyrings/docker.gpg
sudo chmod a+r /etc/apt/keyrings/docker.gpg
echo \
  "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu \
  $(. /etc/os-release && echo "$VERSION_CODENAME") stable" | \
  sudo tee /etc/apt/sources.list.d/docker.list > /dev/null
sudo apt-get update
sudo apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
```

### 2.3. Setup Directory & Environment
Create the deployment directory on the server:
```bash
sudo mkdir -p /opt/avtofast
sudo chown -R $USER:$USER /opt/avtofast
cd /opt/avtofast
```

Copy `docker-compose.prod.yml` and `.env.example` into `/opt/avtofast/`:
```bash
cp docker-compose.prod.yml /opt/avtofast/
cp .env.example /opt/avtofast/.env
```
Edit `/opt/avtofast/.env` and supply production values:
- `POSTGRES_PASSWORD=<strong_random_password>`
- `JWT_SECRET=` output of `openssl rand -hex 32` (the API and bot refuse to start
  in production with an empty or example secret)
- `TELEGRAM_BOT_TOKEN=` from @BotFather (required in production)
- `WEBAPP_URL=https://app.avtofast.uz`
- `API_BASE_URL=https://api.avtofast.uz/v1`

`docker-compose.prod.yml` is sized for a 2 GB host (t3.small). Add swap so a
build or a spike cannot OOM the box:
```bash
sudo fallocate -l 2G /swapfile && sudo chmod 600 /swapfile && sudo mkswap /swapfile && sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
```

### 2.4. SSL Certificate Setup via Certbot & Nginx
Install Certbot and Nginx:
```bash
sudo apt-get install -y nginx certbot python3-certbot-nginx

# One certificate for all three hosts (nginx.conf refers to it by the
# api.avtofast.uz name).
sudo certbot certonly --webroot -w /var/www/certbot \
  -d api.avtofast.uz -d app.avtofast.uz -d admin.avtofast.uz -d avtofast.uz -d www.avtofast.uz \
  --cert-name api.avtofast.uz
```
(Before the first certificate exists, serve only the port-80 block so the
ACME challenge can be answered, or use `certbot --standalone` with nginx stopped.)

Copy `deploy/nginx.conf` to `/etc/nginx/sites-available/api.avtofast.uz`:
```bash
sudo cp deploy/nginx.conf /etc/nginx/sites-available/api.avtofast.uz
sudo ln -sf /etc/nginx/sites-available/api.avtofast.uz /etc/nginx/sites-enabled/
sudo nginx -t
sudo systemctl reload nginx
```

### 2.5. Learner Mini App (app.avtofast.uz)
Build with the production API address baked in (Next.js inlines
`NEXT_PUBLIC_*` at build time), then run it on `127.0.0.1:3000`:
```bash
cd /opt/avtofast-webview
NEXT_PUBLIC_API_URL=https://api.avtofast.uz/v1 npm ci && NEXT_PUBLIC_API_URL=https://api.avtofast.uz/v1 npm run build
# keep it running (systemd, pm2 or a container); for example with pm2:
pm2 start "npx next start -H 127.0.0.1 -p 3000" --name avtofast-webview && pm2 save
```
Build on CI or locally if the server is short of memory, and copy `.next/`,
`public/`, `package.json` and `node_modules/` over.

### 2.6. Admin panel (admin.avtofast.uz)
A static build; nothing runs on the server for it:
```bash
cd avtofast-admin
VITE_API_URL=https://api.avtofast.uz/v1 npm ci && VITE_API_URL=https://api.avtofast.uz/v1 npm run build
rsync -a --delete dist/ server:/var/www/avtofast-admin/
```
Admins sign in with a one-time code from @avtofast_bot. Grant the role once
the person has pressed /start in the bot (and shared their phone, to sign in
with it):
```bash
docker compose -f docker-compose.prod.yml exec api /app/bin/admin -grant -telegram 123456789
```

### 2.7. Telegram bot
The `bot` service in `docker-compose.prod.yml` runs `/app/bin/bot` (long
polling, no port). Only one bot process may run per token — stop any local
`make bot` before starting it on the server.

---

## 3. GitHub Secrets Configuration

In your GitHub repository, go to **Settings ➔ Secrets and variables ➔ Actions ➔ New repository secret** and add:

| Secret Name | Description | Example |
| --- | --- | --- |
| `SERVER_HOST` | Production server IP or hostname | `api.avtofast.uz` or `123.45.67.89` |
| `SERVER_USER` | SSH user on the production server | `root` or `deploy` |
| `SSH_PRIVATE_KEY` | Private SSH key authorized in `~/.ssh/authorized_keys` | `-----BEGIN OPENSSH PRIVATE KEY-----...` |
| `SSH_PORT` | SSH port (defaults to 22 if omitted) | `22` |
| `LE_EMAIL` | avtofast-back only, optional: Let's Encrypt expiry notices | `admin@example.com` |

The Telegram bot token is not a GitHub secret: set it once on the server
(`nano /opt/avtofast/.env`, `TELEGRAM_BOT_TOKEN=…`); the deploy fills in the
rest of that file and generates its secrets there.

The four repositories deploy themselves on push: avtofast-back (`main`) →
image on GHCR, `deploy/server-setup.sh` (swap, `.env` with generated secrets,
nginx, certificate), migrations, API and bot; avtofast-webview (`master`) →
image, container `avtofast_webview` on `127.0.0.1:3000`; avtofast-admin and
avtofast-website (`master`) → static files rsynced to `/var/www/…`.

After the first backend deploy, copy the question bank and media once from a
development machine: `deploy/sync-content.sh user@host [ssh-key]`.

> Note: GitHub provides `${{ secrets.GITHUB_TOKEN }}` automatically with read/write access to GitHub Container Registry (GHCR).

---

## 4. Initial Launch & Seeding

On the production server, start Postgres and Redis first:
```bash
cd /opt/avtofast
docker compose -f docker-compose.prod.yml up -d postgres redis
```

Run initial schema migration:
```bash
docker compose -f docker-compose.prod.yml run --rm api /app/bin/migrate -dir=up
```

Seed initial question pack and 4-locale translations:
```bash
docker compose -f docker-compose.prod.yml run --rm api /app/bin/seed
```

Start the API service:
```bash
docker compose -f docker-compose.prod.yml up -d api
```

Verify everything is up and responding:
```bash
curl -I https://api.avtotest.uz/healthz
curl https://api.avtotest.uz/v1/bootstrap
```

---

## 5. Automated Deployments Workflow

Once the above steps are in place:
1. Push any changes to the `main` branch or create a Git tag (`v1.0.0`).
2. GitHub Actions will:
   - Run tests with Go's race detector.
   - Run benchmarks.
   - Build and publish the Docker image to GHCR.
   - SSH into `api.avtotest.uz`.
   - Apply any new migrations in `migrations/`.
   - Perform a rolling restart of the API container without terminating active connections.
   - Verify `http://127.0.0.1:8080/healthz`.

---

## 6. Zero-Downtime & Rollback Methodology

### Zero-Downtime Updates
Fiber handles `SIGTERM` signals gracefully, allowing existing in-flight HTTP requests up to 5 seconds to complete before terminating. The Nginx reverse proxy buffers incoming requests during the 1-2 seconds it takes Docker to switch containers.

### Emergency Rollback
If a deployment fails or a bug is detected:
```bash
# 1. Roll back to previous container image version:
docker compose -f docker-compose.prod.yml up -d --no-deps api:sha-<previous_commit_sha>

# 2. If a database rollback is required:
docker run --rm --network avtofast-back_default --env-file .env \
  ghcr.io/avtofast/avtofast-back:latest /app/bin/migrate -dir=down
```
