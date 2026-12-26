# Soulseekarr

A lightweight, self-hosted Soulseek client with built-in Lidarr integration.

I built Soulseekarr to have a low-memory Soulseek client running on my NAS and to download albums requested by Lidarr automatically.

Its main purpose is to act as a proxy between Lidarr's existing Usenet integration and the Soulseek network. Lidarr can search for albums, grab releases and organize completed downloads. You can also use Soulseekarr independently for manual downloads.

The Go daemon includes a native Soulseek engine, embedded Svelte web UI, SQLite state, bounded searches and configurable transfer concurrency.

## Features

- **Lidarr integration** — interactive and automatic album searches, grabs, download tracking and completed-download handling.
- **Web client** — live search, track and album selection, peer browsing, private chat and file downloads.
- **Persistent transfers** — resumable downloads, queues, retries, pause and cancel.
- **Sharing** — index existing music libraries and upload files to Soulseek peers.
- **Bandwidth management** — configurable speed limits, connection limits and weekly transfer schedules.
- **Remote access** — web authentication, REST API, live events, diagnostics and optional MCP support.

## How it works

Soulseekarr exposes two Usenet-compatible interfaces that Lidarr already supports.

| Interface | Purpose |
| --- | --- |
| **Newznab indexer** | Turns artist and album queries into live Soulseek searches. |
| **SABnzbd download client** | Queues the selected album and reports progress and completion to Lidarr. |

The NZB acts as a reference to the selected Soulseek release. All audio files come directly from Soulseek peers. Only Lidarr and Soulseekarr are required for this workflow.

```mermaid
sequenceDiagram
    participant L as Lidarr
    participant A as Soulseekarr
    participant S as Soulseek network
    L->>A: Search artist and album (Newznab)
    A->>S: Search and browse peer folders
    S-->>A: Available album files
    A-->>L: Matching releases with NZB links
    L->>A: Fetch selected NZB
    A-->>L: NZB with release reference
    L->>A: Submit NZB (SABnzbd API)
    A->>S: Request selected album files
    loop During download
        S-->>A: Audio data from peer
        L->>A: Poll queue and history
        A-->>L: Download progress
    end
    L->>A: Poll history
    A-->>L: Completed album folder
    Note over L: Import and rename into music library
```

## Getting started

### Docker (including Synology)

Import an [AMD64 or ARM64 release image](deploy/synology/README.md#pick-the-archive) or build from the repository root. Source and release archives are on [GitHub](https://github.com/angedelamort/soulseekarr).

```sh
docker build -t angedelamort/soulseekarr:latest .
```

1. Copy [.env.example](deploy/synology/.env.example) to `.env` alongside [compose.yaml](deploy/synology/compose.yaml). Match `SOULSEEKARR_IMAGE_TAG` to your image tag (default `latest`).
2. Set `PUID` and `PGID` to the numeric user and group IDs that own the mounted folders (default `1000`). Set `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD` (at least 12 characters) for web sign-in.
3. Set `SOULSEEKARR_DOWNLOADS_DIR` to a dedicated downloads folder and `SOULSEEKARR_SHARES_DIR` to your music library. The Compose file uses these mounts by default.

   | Host folder | Container path | Access |
   | --- | --- | --- |
   | `./config` | `/config` | Read/write |
   | `./downloads` | `/downloads` | Read/write |
   | `./shares` | `/shares` | Read-only |

4. Start the container from the directory containing the Compose file.

   ```sh
   docker compose up -d
   ```

5. Open the web UI at `http://<your-host>:8842`, sign in and follow the first-time setup below.

Default TCP ports are `8842` for HTTP and `50300` for Soulseek peers. Both are configurable in `.env`.

On first start, Soulseekarr creates `/config/config.yaml`. Keep `/config` private and on local storage for SQLite and saved credentials.

For image import, deployment on a NAS and updates, see the [Synology Container Manager guide](deploy/synology/README.md).

### First-time setup

- In **Settings → General**, enter your Soulseek username and password and click **Connect**. Credentials are saved privately beside the database.
- Set **Completed downloads** and **Incomplete downloads**. Container defaults are `/downloads/complete` and `/downloads/.incomplete`. Both must be on the same filesystem for hard-link finalization.
- In **Shares**, add your music library (`/shares` by default) to index it. Keep raw downloads outside the library.
- Use **Settings → Access** to manage web sign-in and **Settings → Diagnostics → Run checks** to review the setup.

Folder settings persist in SQLite and take precedence over YAML defaults. Leave `SOULSEEKARR_DOWNLOAD_DIR` and `SOULSEEKARR_SHARE_ROOTS` unset to manage them in the app. [Example configuration](config.example.yaml)

## Connect Lidarr

1. In **Settings → Lidarr**, enable the bridge, choose a **Newznab test album** available on Soulseek and save. The setup cards show each API key and endpoint.
2. In Lidarr, turn on **Show Advanced**. Add a **SABnzbd** download client using the Soulseekarr host, port and download-client API key, URL Base `/integrations/lidarr/sabnzbd` and category `soulseekarr`. Test and save.
3. Add a **Newznab** indexer with the Soulseekarr URL, API Path `/integrations/lidarr/newznab/api`, indexer API key and categories `3000, 3010, 3040`. Select the SABnzbd entry as its download client. Enable Interactive Search, disable RSS, test and save.
4. [Mount Soulseekarr's completed downloads in Lidarr](#give-lidarr-access-to-completed-downloads) and enable **Completed Download Handling**.
5. Try an interactive album search. After a successful import, you can enable Automatic Search for Wanted searches.

Under **Connect to Lidarr (optional)**, save Lidarr's URL and API key to compare available files against expected track lists. The bridge supports single-disc FLAC and MP3 albums from one peer per result.

[Detailed Lidarr setup and troubleshooting](docs/lidarr-integration.md#setup)

### Give Lidarr access to completed downloads

Soulseekarr's SABnzbd-compatible download client reports the finalized path of each completed grab. With the default settings, this is `/downloads/complete/lidarr/<album-job>`. Lidarr needs read/write access to the same physical folder from inside its own container.

For example, on Synology, add the following completed-download mount to the Lidarr container alongside its existing volumes.

| Container | NAS host folder (example) | Container path | Access |
| --- | --- | --- | --- |
| Soulseekarr | `/volume1/docker/soulseekarr/downloads` | `/downloads` | Read/write |
| Lidarr | `/volume1/docker/soulseekarr/downloads/complete` | `/downloads/complete` | Read/write |

Use the actual host folder mapped to `/downloads` in your Soulseekarr container, followed by `/complete`. If Lidarr already mounts another download client's folder at `/downloads`, the `/downloads/complete` child mount can coexist with it. Recreate the Lidarr container with the new volume so that the completed album is visible at the reported path. If you configure a custom completed-download folder in Soulseekarr, use that folder's corresponding host path and container path instead.

If you prefer to mount the same completed folder at a different path, such as `/soulseekarr-complete`, add a **Remote Path Mapping** in Lidarr under **Settings → Download Clients**. Set **Host** to the Soulseekarr SABnzbd client's host, **Remote Path** to `/downloads/complete/`, and **Local Path** to `/soulseekarr-complete/`. This translates the download client's path into the path Lidarr can access.

If Activity shows **Downloaded - Waiting to Import** with “No files found are eligible for import,” verify that Lidarr can open the completed album folder and read its audio files. Check the volume mount, optional path mapping, and filesystem permissions.

### Downloads and your music library

Lidarr grabs are imported automatically. A Lidarr grab stays in the queue while Soulseekarr retries missing peers or you replace unfinished tracks. Cancel the transfer when you want Lidarr to treat that grab as failed.

For an album you downloaded directly, right-click the completed transfer in **Transfers** or **History** and choose **Send to Lidarr**. The button in the Actions column does the same thing. Soulseekarr reports the original folder as a completed download through the SABnzbd bridge. Lidarr needs access to that folder and Completed Download Handling enabled. If the artist is missing, add them and let their albums refresh. Check **Activity → Queue** with **Show Unknown** enabled for unmatched downloads. If matching still fails, use **Wanted → Manual Import**.

```mermaid
flowchart TD
    A["Soulseekarr transfer queue"] --> B["Incomplete downloads (/downloads/.incomplete)"]
    B -->|Finalize| C["Completed downloads (/downloads/complete)"]
    C -->|"Automatic import for Lidarr grabs"| D["Organized music library"]
    C -->|"Optional Manual Import"| D
    D -->|"Share via /shares (read-only)"| E["Soulseekarr share index"]
```

Lidarr needs write access to its library, which Soulseekarr can share read-only.

[Library organization and shared paths](docs/library-import.md)

## Transfer limits and schedule

- **Settings → Transfers** controls total upload and download rates (KiB/s), peer connections, upload slots and concurrent downloads. A rate of `0` means unlimited speed, and `0` upload slots disables uploads.
- **Settings → Schedule** lets you choose a time zone, paint permitted transfer hours, then enable and save the schedule. Outside those hours, Soulseek stays connected and downloads pause until they can resume from their partial files. Interrupted uploads depend on peers requesting a retry.

Canceled jobs retain partial data until discarded explicitly.

## REST, SSE and MCP

Create an **Operator** or **Diagnostics only** bearer key in **Settings → API keys**. REST provides automation, with live updates via SSE. `/healthz` reports liveness and `/readyz` reports database readiness.

For MCP, set `mcp.enabled: true` in YAML and restart. Create an MCP key and connect using Streamable HTTP at `http://localhost:8842/mcp` with `Authorization: Bearer <key>`. Starting searches, browsing peers and queueing files through MCP require `mcp.allow_mutations: true` and an **MCP read and write** key.

For remote browser access, use an HTTPS reverse proxy, preserve the original Host header and set `http.secure_cookies: true`.

[REST API](api/openapi.yaml) · [Diagnostics API](api/diagnostics.openapi.yaml) · [Remote access](docs/remote-diagnostics.md)

## Run locally

Install Go and Node.js (versions in [go.mod](go.mod) and [Dockerfile](Dockerfile)). Node.js is only required to build the embedded UI.

Use a local demo with fictional peers, generated file bytes and isolated state in `data/demo/`.

**Windows PowerShell**

```powershell
.\scripts\dev.ps1 --demo
```

**Linux/macOS**

```sh
bash scripts/dev.sh --demo
```

The scripts rebuild the UI, free port `8842` and start the daemon. Open [http://127.0.0.1:8842](http://127.0.0.1:8842), search for **Night Atlas** or **Meridian**, or message `needlecraft` in **Chat**.

For a live connection, copy [config.example.yaml](config.example.yaml) to `config.yaml`, set `http.admin_username` and `http.admin_password` (or `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD`), then run the same script without `--demo`. Connect your Soulseek account in the web UI. Existing Soulseek credentials in YAML are supported as a startup fallback.

### Development and verification

```sh
cd web
npm ci
npm run check
npm run build
npx playwright install chromium
npm test
cd ..
go vet ./...
go test ./...
go test -race ./...
```

The race detector requires a C compiler. Browser tests use an isolated demo daemon. Go tests include local Soulseek network fixtures, persistent transfer recovery and the Lidarr bridge.

[Implementation status and verified behavior](docs/implementation.md) · [Architecture](docs/architecture.md) · [Project design](PROJECT.md)

## License

Soulseekarr is licensed under the [GNU General Public License v3.0](LICENSE.md), the same license used by Lidarr and the other Arr apps.
