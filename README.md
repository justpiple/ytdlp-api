# yt-dlp Media Downloader & Search API

A lightweight **Go + Gin** REST API wrapping [`yt-dlp`](https://github.com/yt-dlp/yt-dlp), [`gallery-dl`](https://github.com/mikf/gallery-dl), and `ffmpeg` for extracting metadata, searching tracks/videos, and auto-downloading videos, audio, photos, and carousels across major platforms. Designed for private/internal Docker deployments without authentication.

> **API Reference:** See [API.md](API.md) for endpoints and examples, or open `/swagger/index.html` when running.

---

## Supported Platforms

| Platform | Features | Endpoints |
| :--- | :--- | :--- |
| **YouTube** | Video, Audio, Search | `/api/v1/youtube/{search,video,audio}` |
| **TikTok** | Video, Audio, Carousel | `/api/v1/tiktok/download` |
| **Instagram** | Reels, Videos, Photos, Carousels, Stories | `/api/v1/instagram/download` |
| **Threads** | Video, Image, Carousel | `/api/v1/threads/download` |
| **X (Twitter)** | Video, GIF, Images, Multi-item | `/api/v1/twitter/download` |
| **SoundCloud** | Search, Audio-only | `/api/v1/soundcloud/{search,download}` |
| **Facebook** | Reels, Watch, Public Video/Image | `/api/v1/facebook/download` |
| **Pinterest** | Image, Video, GIF, Carousel | `/api/v1/pinterest/download` |
| **Universal** | Auto-detect + [1,000+ `yt-dlp`](https://github.com/yt-dlp/yt-dlp/blob/master/supportedsites.md) / [`gallery-dl`](https://github.com/mikf/gallery-dl/blob/master/docs/supportedsites.md) sites | `/api/v1/{info,download,search}` |

---

## Quick Start

### Docker Compose

```bash
cp .env.example .env
docker compose up -d --build
```

### Prebuilt Image (GHCR)

```bash
docker pull ghcr.io/justpiple/ytdlp-api:latest
docker run -d --name ytdlp-api \
  -p 8080:8080 \
  -v ytdlp_cookies:/app/cookies \
  ghcr.io/justpiple/ytdlp-api:latest
```

### Local Development

Requires **Go 1.26+**, `yt-dlp`, `gallery-dl` (plus `PySocks` for SOCKS proxy support, see [`requirements.txt`](requirements.txt)), `ffmpeg`, and `deno`.

```bash
make swag        # Regenerate Swagger specs in docs/
make test-race   # Run tests with -race and -shuffle=on
make run         # Start server on :8080
```

---

## Configuration

Configure via `.env` or environment variables (see [`.env.example`](.env.example)). All variables include `${VAR:-default}` bindings in [`docker-compose.yml`](docker-compose.yml) so PaaS tools like Coolify auto-populate defaults for customization:

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PORT` | `8080` | HTTP listening port |
| `GIN_MODE` | `release` | Gin mode (`debug`, `release`, `test`) |
| `BASE_URL` | `""` | Base URL for generated `download_url` links (auto-detected if empty) |
| `LOG_LEVEL` | `info` | JSON log level (`debug`, `info`, `warn`, `error`) |
| `PROXY_URL` | `""` | Default upstream proxy (`http://...` or `socks5://...`) |
| `POT_PROVIDER_URL` | `""` | YouTube PO Token HTTP provider URL (set to `http://bgutil-provider:4416` in [`docker-compose.yml`](docker-compose.yml)) |
| `YTDLP_EXTRACTOR_ARGS` | `""` | Optional extra `--extractor-args` value forwarded to `yt-dlp` |
| `YTDLP_FORCE_IPV4` | `false` | Force `yt-dlp` to use IPv4 (`--force-ipv4`), useful when a VPS IPv6 subnet is flagged by YouTube |
| `YTDLP_PATH` | `yt-dlp` | Path or command name for `yt-dlp` |
| `GALLERYDL_PATH` | `gallery-dl` | Path or command name for `gallery-dl` |
| `FFMPEG_PATH` | `ffmpeg` | Path or command name for `ffmpeg` |
| `COOKIES_FILE` | `""` | Fallback global Netscape `cookies.txt` path |
| `COOKIES_DIR` | `./cookies` | Directory for per-platform cookies (single `<platform>.txt` or multi-cookie `<platform>/*.txt`, `<platform>_*.txt`, `<platform>-*.txt`) |
| `COOKIE_COOLDOWN` | `5m` | Cooldown before reusing a cookie that hit an upstream block/rate-limit (`0s` disables cooldown) |
| `COOKIE_MAX_RETRIES` | `2` | Extra cookie rotation retries per request on upstream block/unreadable cookie (`0` disables retries) |
| `COOKIE_ADMIN_TOKEN` | `""` | Optional token (`X-Cookie-Token` or `Authorization: Bearer`) required for `/api/v1/cookies` endpoints |
| `TEMP_DIR` | `/tmp/ytdlp-api` | Temporary storage path for downloaded files |
| `FILE_TTL` | `15m` | TTL before hosted temporary files expire |
| `CLEANUP_INTERVAL` | `5m` | Cleanup interval for expired temporary files |
| `MAX_CONCURRENT_DOWNLOADS` | `4` | Max concurrent `yt-dlp`/`ffmpeg` processes |
| `DOWNLOAD_TIMEOUT` | `5m` | Per-download timeout |
| `INFO_TIMEOUT` | `45s` | Metadata & search timeout |
| `MAX_FILESIZE` | `100M` | Default `--max-filesize` limit |
| `MAX_PLAYLIST_ITEMS` | `10` | Max items downloaded for carousel/playlist URLs |
| `CONCURRENT_FRAGMENTS` | `4` | Parallel fragment downloads (`--concurrent-fragments`) for HLS/DASH streams |
| `FFMPEG_PRESET` | `veryfast` | `libx264` preset used when transcoding non-H.264 video (`ultrafast`..`veryslow`) |

---

## Cookies, PO Token & Proxy

- **API-managed & rotating cookies (no host bind-mount required):** Add, list, and delete Netscape cookies for any supported platform (`youtube`, `tiktok`, `instagram`, `threads`, `twitter`, `soundcloud`, `facebook`, `pinterest`, or `generic`) directly via `/api/v1/cookies` (JSON or multipart file upload). In Docker Compose, cookies are persisted in the writable `ytdlp_cookies` named volume (`/app/cookies`).
- **Multi-cookie rotation & cooldown:** Uploading multiple named cookies for a platform (for example `youtube` slots `acc1`, `acc2`) automatically enables round-robin rotation across all engines (`yt-dlp`, `gallery-dl`, `threads`). Any cookie that triggers a bot-check or rate limit (`403`/`429`) is placed in cooldown (`COOKIE_COOLDOWN`) while the request fails over to the next healthy cookie (up to `COOKIE_MAX_RETRIES`). Each CLI invocation still copies the selected cookie to a temporary file before execution.
- **Global fallback cookies:** Cookies uploaded for `generic` (or `COOKIES_FILE` if configured) act as a fallback for universal sites and platforms without dedicated cookies.
- **Optional admin token:** Set `COOKIE_ADMIN_TOKEN` to require `X-Cookie-Token` or `Authorization: Bearer <token>` on `/api/v1/cookies` routes.
- **YouTube PO Token provider:** [`docker-compose.yml`](docker-compose.yml) runs `brainicism/bgutil-ytdlp-pot-provider:2.0.2` (`bgutil-provider`) on the internal Compose network and configures `POT_PROVIDER_URL=http://bgutil-provider:4416`. The image installs `bgutil-ytdlp-pot-provider` so `yt-dlp` can automatically fetch YouTube Proof-of-Origin (PO) tokens alongside `youtube.txt` cookies.
- **YouTube bot-check tips (`yt-dlp` wiki):** Export `youtube.txt` from a fresh Incognito window using a dedicated account, navigate to `https://www.youtube.com/robots.txt` after closing the main YouTube tab so active JavaScript does not rotate your session cookies, and close the Incognito window immediately after exporting. On VPS hosts with flagged IPv6 ranges, set `YTDLP_FORCE_IPV4=true`.
- **Proxy:** Set `PROXY_URL` globally. It applies to all downloads and info requests.

---

## CI/CD

- [`.github/workflows/ci.yml`](.github/workflows/ci.yml) runs `go vet`, `go test -race -shuffle=on`, builds the Docker image, verifies `/healthz` & `/swagger/index.html` via a container smoke test, and pushes to `ghcr.io/justpiple/ytdlp-api`.
- [`.github/dependabot.yml`](.github/dependabot.yml) tracks [`requirements.txt`](requirements.txt) daily and opens PRs for new `yt-dlp` releases.
