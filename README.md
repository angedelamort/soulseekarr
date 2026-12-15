# Soulseekarr

Soulseekarr is a single-operator Soulseek daemon with an embedded web interface. It provides live search, peer browsing, a persistent download queue, share indexing and uploads, setup diagnostics, and an optional MCP endpoint.

## Run locally

Build the frontend once before building or running the daemon. Node is only needed during development and packaging.

```sh
cd web
npm ci
npm run build
cd ..
go run ./cmd/soulseekd --demo
```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080) and search for **Night Atlas** or **Meridian**. Demo mode uses fictional peers and generated file bytes and keeps its state under `data/demo/`. Try **Chat** with `needlecraft` for a simulated reply. Real Soulseek searches, transfers, and private chat require a live connection.

To connect to Soulseek, copy [config.example.yaml](config.example.yaml) to `config.yaml`, set `soulseek.username`, and provide `SLSK_PASSWORD_FILE` and `API_TOKEN_FILE` in the daemon's environment. Each variable points to a file containing only the corresponding secret. The daemon also accepts `SLSK_PASSWORD` and `API_TOKEN` when the corresponding file is unset.

```sh
go run ./cmd/soulseekd --config config.yaml
```

Use the bootstrap API key on the first-run screen to set a browser username and password. For remote browser use, put the service behind an HTTPS reverse proxy, preserve the original Host header, and set `http.secure_cookies: true`. The browser sign-in setting and scoped keys persist in the SQLite database. In **Settings → API keys**, choose **Operator** for remote configuration and other REST operations, or **Diagnostics only** for health reports and setup checks.

Set **Settings → General → Completed downloads** to an existing directory as seen by the daemon. Newly queued downloads use that folder. Set the incomplete-download directory in YAML. Add and remove folders from **Shares**. Saving shares triggers an index scan. UI and REST folder settings persist in SQLite and take precedence over YAML defaults.

Set `SOULSEEKARR_DOWNLOAD_DIR=/downloads/complete` or `SOULSEEKARR_SHARE_ROOTS='[{"name":"Music","path":"/shares/music"}]'` in the daemon environment to manage those settings at deployment time. Environment values override SQLite and YAML. Use `[]` for an empty share list. For containers, enter the paths inside the container.

For Synology, see the [Container Manager setup and release workflow](deploy/synology/README.md). Keep SQLite on local storage and keep the incomplete and complete download directories on the same filesystem. Downloads use an atomic hard link into the completed directory and clean up the partial after the new state is durable. Keep those directories under the daemon account's control. Canceled jobs retain partial data until you discard it explicitly.

## Bandwidth and weekly schedule

**Settings → Transfers** sets total upload and download rates, peer connection capacity, upload slots, and concurrent downloads overall and per peer. Rates are in KiB/s across all file transfers in each direction. A rate of `0` leaves that direction unlimited, and `0` upload slots turns off uploads. Lower connection and concurrency limits take effect as existing connections and transfers finish. YAML provides startup defaults before these settings are saved in SQLite.

In **Settings → Schedule**, choose a time zone, paint allowed hours, then enable the schedule and save. **Add nights** allows 22:00–07:00 daily. **Add weekdays** adds Monday through Friday, 09:00–17:00. Paused hours stop file transfers while Soulseek stays connected. Downloads return to the queue and resume from their partial files. Interrupted uploads depend on the remote client to request a retry. The REST settings endpoint is `/api/v1/settings/traffic`.

## Lidarr

Open **Settings → Lidarr**, enter **Lidarr URL** and **Lidarr API key**, then run **Test connection**. That reads the version and configured library roots. Set **Download path in Lidarr** to the path Lidarr sees for Soulseekarr's completed-download directory when the containers use different mounts. If you select a library root, setup checks validate that root against the list Lidarr returns. Save the connection to make **Import with Lidarr** available on completed jobs.

The connection is stored beside the SQLite database in a dedicated private file. The key is write-only through the app and is never returned by the API. Before any connection has been saved, `LIDARR_URL`, `LIDARR_API_KEY`, and `LIDARR_DOWNLOAD_PATH` can seed these settings from the daemon environment. The Synology Compose file can pass them through from its project `.env`. A directly launched Go binary uses its process environment. An ignored `.env` file in the workspace is input for Compose or your launcher.

The import action checks that Lidarr sees the completed folder through Manual Import, then submits a copy-oriented scan and saves the command ID. Lidarr chooses the artist, release, and final library destination. A completed command reports Lidarr's task state. Verify the tracks in Lidarr after an import. Manual Import in Lidarr remains available for matching a different edition or adding an artist. [Lidarr API documentation](https://lidarr.audio/docs/api/) · [Lidarr import troubleshooting](https://wiki.servarr.com/lidarr/troubleshooting)

To start a search or grab from inside Lidarr, enable the optional bridge and add Soulseekarr as both a **Newznab** indexer and a **SABnzbd** download client. Soulseekarr downloads the album over Soulseek and reports the completed folder for Lidarr to import. [Set up Lidarr search and grab](docs/lidarr-integration.md#setup)

## REST, SSE, and MCP

Use an operator bearer key from a script or a browser session with its CSRF token. `/healthz` reports process liveness. `/readyz` reports local database readiness so the UI stays usable during a Soulseek outage. REST supports async search, browse, diagnostics, and transfer creation. Search pages use cursors tied to the query filters, sort, and result revision. The SSE stream supplies updates and a reset event if replay has expired. [REST contract](api/openapi.yaml) · [Diagnostics contract](api/diagnostics.openapi.yaml)

To use MCP, set `mcp.enabled: true` in YAML and restart. Create an MCP key in **Settings → API keys**. Connect the client to `http://127.0.0.1:8080/mcp` using Streamable HTTP and `Authorization: Bearer <key>`. Read keys can inspect results, transfers, and status. To enable tools that start searches, browse or queue files, set `mcp.allow_mutations: true` and use an MCP read-and-write key. Queue tools take explicit result IDs and a destination profile.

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
