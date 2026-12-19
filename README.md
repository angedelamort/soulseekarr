# Soulseekarr

Soulseekarr is a single-operator Soulseek daemon with an embedded web interface. It provides live search, peer browsing, a persistent download queue, share indexing and uploads, setup diagnostics, and an optional MCP endpoint.

## Run locally

Node is only needed during development and packaging. The UI is embedded into the Go binary at compile time, so rebuild the frontend whenever you change `web/` before starting the daemon.

Fastest loop (rebuilds UI, frees port 8842, then starts):

```powershell
.\scripts\dev.ps1
```

```sh
bash scripts/dev.sh
```

Pass `--demo` to either script for the local fixture. Manual steps:

```sh
cd web
npm ci
npm run build
cd ..
go run ./cmd/soulseekd --demo
```

Open [http://127.0.0.1:8842](http://127.0.0.1:8842) and search for **Night Atlas** or **Meridian**. Demo mode uses fictional peers and generated file bytes and keeps its state under `data/demo/`. Try **Chat** with `needlecraft` for a simulated reply. Real Soulseek searches, transfers, and private chat require a live connection. After a rebuild, a normal browser reload is enough to pick up the new UI.

To connect to Soulseek, open **Settings → General**, enter the Soulseek username and password, and click **Connect**. Soulseekarr saves the account beside the SQLite database in a private file and signs in without a restart. Existing `soulseek.username` and `soulseek.password` values in `config.yaml` still work as a startup fallback until an account is saved in the app. Keep that file private.

Set `admin_username` and `admin_password` under `http` in `config.yaml` to create the first browser account. Use a password of at least 12 characters. `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD` override those fields when they are set.

```sh
go run ./cmd/soulseekd --config config.yaml
```

Sign in with the browser credentials you chose. Soulseekarr saves the password hash in SQLite during first-run setup. Change saved credentials under **Settings → Access**. For remote browser use, put the service behind an HTTPS reverse proxy, preserve the original Host header, and set `http.secure_cookies: true`. In **Settings → API keys**, choose **Operator** for remote configuration and other REST operations, or **Diagnostics only** for health reports and setup checks. Create those keys in the app after it is running.

Set **Settings → General → Completed downloads** and **Incomplete downloads** to directories as seen by the daemon. Soulseekarr creates either folder if it is missing. Newly queued downloads use those folders. Add and remove folders from **Shares**. Saving shares triggers an index scan. UI and REST folder settings persist in SQLite and take precedence over YAML defaults.

## Container

Map three host folders into the container. Use a downloads folder that belongs to Soulseekarr, separate from another client's queue.

| Host folder | Container path | Access |
| --- | --- | --- |
| Configuration | `/config` | Read/Write |
| Downloads | `/downloads` | Read/Write |
| Library | `/shares` or `/shares/music` | Read-Only |

`/config` holds `config.yaml`, `state.db`, and the saved Lidarr connection. Keep that folder on local storage. `/downloads` holds incomplete and completed files on the same filesystem, because a finished download is hard-linked into the completed folder. Add more libraries with extra mounts under `/shares`.

On first start the image writes `/config/config.yaml` when that file is missing. Connect the Soulseek account under **Settings → General**. `soulseek.username` and `soulseek.password` in that file remain a startup fallback. Keep the config folder private. The container defaults are:

```yaml
transfers:
  incomplete_dir: /downloads/.incomplete
  completed_dir: /downloads/complete
```

**Settings → General** lets you set **Completed downloads** and **Incomplete downloads** to container paths such as `/downloads/complete` and `/downloads/.incomplete`. Soulseekarr creates either folder if it is missing. Both folders must stay on the same filesystem so a finished download can be hard-linked into the completed folder. Add `/shares/music` under **Shares**, using the path inside the container. Saving shares triggers an index scan. Keep completed downloads out of Shares.

Set `PUID` and `PGID` to the numeric IDs of the NAS account that owns the mounted folders. On the NAS, `id` prints `uid=` and `gid=`. The defaults are `1000`. The entrypoint takes ownership of `/config` and `/downloads`, then runs the daemon as that account. Publish TCP `8842` for the web UI and TCP `50300` for Soulseek peers.

| Variable | Use |
| --- | --- |
| `PUID` and `PGID` | NAS user and group IDs for `/config` and `/downloads`. |
| `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD` | First browser account when those YAML fields are empty. Set both, or neither. |
| `SOULSEEKARR_PEER_PORT` | Listen port when it differs from `50300`. Match the published peer port. |
| `TZ` | Optional container clock, such as `America/Toronto`. **Settings → Schedule** can also use an IANA time zone. |
| `SOULSEEKARR_DOWNLOAD_DIR` | Overrides the completed-download folder. |
| `SOULSEEKARR_SHARE_ROOTS` | JSON array that overrides share folders. |

Leave the last two unset to manage folders in the app. UI and REST folder settings persist in SQLite and take precedence over YAML defaults.

For Synology image import and Compose, see the [Container Manager setup and release workflow](deploy/synology/README.md). Keep the incomplete and completed directories under the daemon account's control. Canceled jobs retain partial data until you discard it explicitly.

## Bandwidth and weekly schedule

**Settings → Transfers** sets total upload and download rates, peer connection capacity, upload slots, and concurrent downloads overall and per peer. Rates are in KiB/s across all file transfers in each direction. A rate of `0` leaves that direction unlimited, and `0` upload slots turns off uploads. Lower connection and concurrency limits take effect as existing connections and transfers finish. YAML provides startup defaults before these settings are saved in SQLite.

In **Settings → Schedule**, choose a time zone, paint allowed hours, then enable the schedule and save. **Add nights** allows 22:00–07:00 daily. **Add weekdays** adds Monday through Friday, 09:00–17:00. Paused hours stop file transfers while Soulseek stays connected. Downloads return to the queue and resume from their partial files. Interrupted uploads depend on the remote client to request a retry. The REST settings endpoint is `/api/v1/settings/traffic`.

## Lidarr

To search and grab from inside Lidarr, turn on **Enable Lidarr bridge** under **Settings → Lidarr** and click **Save settings**. Use the generated keys and paths shown there to add Soulseekarr as a **SABnzbd** download client and a **Newznab** indexer. Give Lidarr access to the completed-download folder and enable Completed Download Handling. Lidarr talks to Soulseekarr using the bridge keys and imports the completed files. [Set up Lidarr search and grab](docs/lidarr-integration.md#setup)

Open **Connect to Lidarr (optional)** under **Settings → Lidarr** and save the **Lidarr URL** and **Lidarr API key** to check expected album tracks before a grab.

Soulseekarr stores the optional connection beside the SQLite database in a private file. The key is write-only through the app.

Albums queued in Soulseekarr finish in the completed-download folder. Import those files from Lidarr with **Wanted → Manual Import**. Lidarr chooses the artist, release, and library destination. Give Lidarr access to the completed-download folder, using the path Lidarr sees. [Lidarr import troubleshooting](https://wiki.servarr.com/lidarr/troubleshooting)

## REST, SSE, and MCP

Use an operator bearer key from a script or a browser session with its CSRF token. `/healthz` reports process liveness. `/readyz` reports local database readiness so the UI stays usable during a Soulseek outage. REST supports async search, browse, diagnostics, Soulseek account connection, and transfer creation. Search pages use cursors tied to the query filters, sort, and result revision. The SSE stream supplies updates and a reset event if replay has expired. [REST contract](api/openapi.yaml) · [Diagnostics contract](api/diagnostics.openapi.yaml)

To use MCP, set `mcp.enabled: true` in YAML and restart. Create an MCP key in **Settings → API keys**. Connect the client to `http://127.0.0.1:8842/mcp` using Streamable HTTP and `Authorization: Bearer <key>`. Read keys can inspect results, transfers, and status. To enable tools that start searches, browse or queue files, set `mcp.allow_mutations: true` and use an MCP read-and-write key. Queue tools take explicit result IDs and a destination profile.

## Verification and scope

```sh
go vet ./...
go test ./...
go test -race ./...
cd web
npm run check
npm run build
npx playwright install chromium
npm test
```

Run the race detector with a C compiler on your PATH. Browser tests start an isolated demo daemon and cover desktop and mobile layouts. The fake network verifies login, reconnect, search, peer browse, direct and relayed file connections, uploads, and restart offsets. The Lidarr fixture verifies setup, redaction, preflight, idempotent command submission, and command status. The optional live Soulseek check uses only the dedicated account and performs login without a search.

[Implementation notes and open milestones](docs/implementation.md) keep the design proposals in [PROJECT.md](PROJECT.md) in sync with this release.
