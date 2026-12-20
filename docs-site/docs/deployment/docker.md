---
sidebar_position: 1
title: Docker
description: Running Mahresources in Docker containers
---

# Docker Deployment

:::danger Security Warning
Authentication is **off by default**. Never expose Docker containers directly to the internet -- always use a reverse proxy with authentication. See [Reverse Proxy](./reverse-proxy.md) for setup instructions. Built-in [Authentication & RBAC](../features/authentication.md) (`-auth`) adds per-user accounts on top.
:::

## Building the Image

No pre-built Docker image is published. Build it locally from the repository root:

```bash
git clone https://github.com/egeozcan/mahresources.git
cd mahresources
docker build -t mahresources .
```

Or use the [template Dockerfile](#template-dockerfile) below if you want to customize the build.

## Quick Start with Docker Run

```bash
docker run -d \
  --name mahresources \
  -p 8181:8181 \
  -v mahresources-data:/app/data \
  -v mahresources-files:/app/files \
  -e DB_TYPE=SQLITE \
  -e DB_DSN=/app/data/mahresources.db \
  -e FILE_SAVE_PATH=/app/files \
  -e BIND_ADDRESS=0.0.0.0:8181 \
  mahresources
```

## Docker Compose

### SQLite Configuration

Create a `docker-compose.yml` file:

```yaml
services:
  mahresources:
    build: .                     # build from local Dockerfile
    container_name: mahresources
    restart: unless-stopped
    ports:
      - "8181:8181"
    volumes:
      - app-data:/app/data       # SQLite database
      - app-files:/app/files     # uploaded files
      - ./plugins:/app/plugins   # plugin scripts (optional)
    environment:
      - DB_TYPE=SQLITE
      - DB_DSN=/app/data/mahresources.db
      - FILE_SAVE_PATH=/app/files
      - BIND_ADDRESS=0.0.0.0:8181
    healthcheck:
      test: ["CMD", "wget", "-q", "--spider", "http://localhost:8181/notes"]
      interval: 30s
      timeout: 5s
      retries: 3

volumes:
  app-data:    # persist database across restarts
  app-files:   # persist uploaded files across restarts
```

The `./plugins` mount serves the directory from your clone, and the location-history plugin's Leaflet files are build output that a fresh clone does not have. If you use that plugin, generate them once on the host before starting (and again after updating the clone):

```bash
npm ci
npm run build-plugins
```

Without them the plugin's map requests `leaflet.js` and `leaflet.css` and gets a 404.

Start the service:

```bash
docker compose up -d
```

### PostgreSQL Configuration

Use PostgreSQL when you need concurrent access or have a large collection:

```yaml
services:
  mahresources:
    build: .                     # build from local Dockerfile
    container_name: mahresources
    restart: unless-stopped
    ports:
      - "8181:8181"
    volumes:
      - app-files:/app/files        # uploaded files
      - ./plugins:/app/plugins      # plugin scripts (optional)
    environment:
      - DB_TYPE=POSTGRES
      - DB_DSN=host=postgres user=mahresources password=secretpassword dbname=mahresources sslmode=disable
      - FILE_SAVE_PATH=/app/files
      - BIND_ADDRESS=:8181
      - JOB_REPLAY_KEY=<your key>     # openssl rand -base64 32, once; keep it
    depends_on:
      postgres:
        condition: service_healthy  # wait for DB to be ready

  postgres:
    image: postgres:16-alpine
    container_name: mahresources-postgres
    restart: unless-stopped
    volumes:
      - postgres-data:/var/lib/postgresql/data
    environment:
      - POSTGRES_USER=mahresources
      - POSTGRES_PASSWORD=secretpassword    # change this
      - POSTGRES_DB=mahresources
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U mahresources"]
      interval: 5s
      timeout: 5s
      retries: 5

volumes:
  app-files:     # persist uploaded files across restarts
  postgres-data:
```

## Environment Variables

All configuration options can be set via environment variables. The most common ones:

| Variable | Description | Example |
|----------|-------------|---------|
| `DB_TYPE` | Database type | `SQLITE` or `POSTGRES` |
| `DB_DSN` | Database connection string | `/data/db/mahresources.db` |
| `FILE_SAVE_PATH` | File storage directory | `/data/files` |
| `BIND_ADDRESS` | Server bind address | `:8181` |
| `FFMPEG_PATH` | Path to FFmpeg binary | `/usr/bin/ffmpeg` |
| `LIBREOFFICE_PATH` | Path to LibreOffice | `/usr/bin/soffice` |
| `SKIP_FTS` | Skip full-text search init | `1` |
| `HASH_WORKER_DISABLED` | Disable hash worker | `1` |

:::note
The runtime image ships neither ffmpeg nor LibreOffice, so video and office-document thumbnails are unavailable until those packages are added to the runtime `apk add` line. Setting `FFMPEG_PATH` or `LIBREOFFICE_PATH` to a binary that is not in the image does not change that.
:::

## Volume Mounts

Two volumes must persist across container restarts:

1. **Database volume** (`/app/data`) -- the SQLite database file
2. **Files volume** (`/app/files`) -- uploaded resources

Use named volumes (as shown above) or bind mounts.

If using plugins, mount the plugin directory as well:

3. **Plugins volume** (`/app/plugins`) -- Lua plugin scripts. The runtime image contains no plugins, so this mount is what supplies both the bundled plugins and your own; a container started without it runs with none available. Use a bind mount so you can edit plugins on the host.

## Updating

Pull the latest source and rebuild:

```bash
git pull
docker compose build
docker compose up -d
```

## Template Dockerfile

The repository includes a Dockerfile. The repository Dockerfile is configured for development/testing (it uses `test.db` as the default database name and sets `SKIP_FTS=1`, which disables full-text search). The repository `docker-compose.yml` is also a test/CI setup (it includes a Playwright service for E2E tests) and is not a production deployment template. The template below is a production-ready alternative:

```dockerfile
# Stage 1: Build frontend assets
FROM node:20-alpine AS frontend-builder
WORKDIR /app
COPY package*.json ./
RUN npm ci
# The whole tree: src/ imports JSON from server/, and Tailwind scans templates/,
# plugins/ and the Go sources for class names.
COPY . .
RUN npm run build-css && npm run build-js

# Stage 2: Build Go binary
FROM golang:1.27.5-alpine AS go-builder
RUN apk add --no-cache gcc musl-dev
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend-builder /app/public/dist ./public/dist
COPY --from=frontend-builder /app/public/tailwind.css ./public/tailwind.css
RUN CGO_ENABLED=1 go build --tags 'json1 fts5' -o mahresources

# Stage 3: Runtime
FROM alpine:3.19
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=go-builder /app/mahresources .
COPY --from=go-builder /app/templates ./templates
COPY --from=go-builder /app/public ./public
RUN addgroup -S mahres && adduser -S mahres -G mahres
RUN mkdir -p /app/data /app/files && chown -R mahres:mahres /app
USER mahres
ENV DB_TYPE=SQLITE
ENV DB_DSN=/app/data/mahresources.db
ENV FILE_SAVE_PATH=/app/files
ENV BIND_ADDRESS=0.0.0.0:8181
EXPOSE 8181
CMD ["./mahresources"]
```

:::note
`gcc` and `musl-dev` are required in the Go build stage because the SQLite driver compiles the bundled SQLite amalgamation through cgo, which is why the build sets `CGO_ENABLED=1`. SQLite is then linked into the binary, so the runtime stage needs only `ca-certificates`.
:::
