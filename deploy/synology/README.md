# Synology deployment and private releases

The import workflow follows Fetcharr’s local release setup. Each Soulseekarr release has its own versioned image and a `latest` copy. Both AMD64 and ARM64 get loadable archives. Use Container Manager's **Image → Action → Import → Add from file** to load the archive. [Synology Container Manager image import](https://kb.synology.com/en-us/DSM/help/ContainerManager/docker_image?version=7)

The Dockerfile builds the Go daemon and embeds the Svelte UI. Use the release workflow to package DSM archives. A local smoke test can build the same Dockerfile before tagging a release.

## Pick the archive

Check that Container Manager is available for your model and DSM version in Package Center. On the NAS, `uname -m` over SSH identifies which archive to choose. [Container Manager supported models](https://www.synology.com/en-us/dsm/packages/ContainerManager)

| NAS reports | Versioned asset for `v0.1.0` | Latest asset |
| --- | --- | --- |
| `x86_64` | `soulseekarr-amd64-v0.1.0.tar.gz` | `soulseekarr-amd64-latest.tar.gz` |
| `aarch64` or `arm64` | `soulseekarr-arm64-v0.1.0.tar.gz` | `soulseekarr-arm64-latest.tar.gz` |

The Go build uses the AMD64 v1 and ARMv8.0 baselines to support older 64-bit CPUs. Container Manager availability still depends on the NAS model and DSM version.

Each archive contains one image tag, either `angedelamort/soulseekarr:v0.1.0` or `angedelamort/soulseekarr:latest` in this example. Download the asset from the private repository’s Releases page while signed in. Use an asset listed by name in the table, then import the compressed file directly. Container Manager uses the local image and needs no GitHub registry credentials. GitHub limits private release access to people with repository access. [GitHub Releases access](https://docs.github.com/en/repositories/releasing-projects-on-github/about-releases) · [Docker image archives](https://docs.docker.com/reference/cli/docker/image/save/)

## Start a Container Manager project

1. Create a project directory on a NAS-local volume, such as `/volume1/docker/soulseekarr`. Place [compose.yaml](compose.yaml) there. Copy [.env.example](.env.example) to `.env`. The image tag, user ID, and both published ports are already filled in. Change a value in `.env` to override it.
2. Create `config` and a dedicated `downloads` folder for Soulseekarr. Point the library mount at the existing music folder. The container uses three mounts: `/config` read/write, `/downloads` read/write, and `/shares` or `/shares/music` read-only. On first start, the image writes `/config/config.yaml` when that file is missing. `/config` also holds `state.db` and the saved Lidarr connection, so keep it on a NAS-local filesystem. Partial and completed files share the `/downloads` mount. The defaults are `/downloads/.incomplete` and `/downloads/complete`. Add more library mounts under `/shares`, then add each container path in **Shares**. Set **Settings → General → Completed downloads** to `/downloads/complete` and **Incomplete downloads** to `/downloads/.incomplete`. Soulseekarr creates either folder if it is missing. [SQLite WAL filesystem requirements](https://www.sqlite.org/wal.html)
3. Open **Settings → General** and connect the Soulseek account. For the first browser sign-in, set `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD` in `.env`, or set `admin_username` and `admin_password` under `http` in the config file. An empty environment value uses the config file. Set `PUID` and `PGID` in `.env` to the NAS account that should own `config` and `downloads`. On the NAS, `id` prints those numbers as `uid=` and `gid=`. `TZ` is optional and sets the container clock when the schedule uses **Local**. Give that identity write access to `config` and `downloads` and read access to the shared files. Keep `config` private on the NAS.
4. Import the selected image and point Container Manager's **Project** setup at the prepared project directory and Compose file. The imported image is `angedelamort/soulseekarr`. Set `SOULSEEKARR_IMAGE_TAG` to the exact tag imported. The default is `latest`. Compose uses the imported image with pull policy `never`. [Compose pull policy](https://docs.docker.com/reference/compose-file/services/#pull_policy)
5. Open the UI on the published HTTP port. The defaults are `8842` for the web UI and `50300` for peer traffic. Change `SOULSEEKARR_HTTP_PORT` or `SOULSEEKARR_PEER_PORT` in `.env` to use different host ports. The peer value is also the port Soulseekarr listens on. Username and password sign-in defaults to enabled. Use **Settings → Access** to change it, **Settings → API keys** to create a key, and **Settings → Lidarr** to connect Lidarr. Leave `SOULSEEKARR_DOWNLOAD_DIR` and `SOULSEEKARR_SHARE_ROOTS` unset to manage folders in the app. None of those keys are required to start the container. [Remote diagnostics and access](../../docs/remote-diagnostics.md)

If you create the container in Container Manager instead of a Compose project, map the same three folders, publish `8842` and `50300`, and add `PUID` and `PGID` with the NAS account IDs.

For library organization, the proposed Synology layout keeps downloads and the organized library in sibling directories on the same NAS volume. The organizing container sees both through a single parent mount. [Proposed library paths](../../docs/library-import.md#synology-paths-and-recovery)

## Update or roll back

Back up `config` with the service stopped or with a consistent SQLite backup. Import the new `latest` archive and recreate the container so it runs from that image. From the project directory over SSH, `docker compose up -d --force-recreate` recreates it using the imported tag. Keep the mounted project directories. To pin or roll back an image, import the matching versioned archive, set `SOULSEEKARR_IMAGE_TAG` to its tag, and recreate. If an update applied an incompatible database migration, restore the matching backup before starting the old version.

## Release workflow

Once the application builds, push a stable tag such as `v0.1.0` to the private GitHub repository. [The release workflow](../../.github/workflows/release.yml) runs [the archive script](../../scripts/release-images.sh) for both Linux architectures. It checks the target architecture, the binary's reported version, and the saved image tag in each archive. A release contains the four archives and `SHA256SUMS`. The versioned and latest images for each architecture come from the same build. The script uses single-platform Docker image exports for DSM import. [Docker single-platform export](https://docs.docker.com/reference/cli/docker/buildx/build/#load)

The [Dockerfile](../../Dockerfile) embeds the locked frontend build in `soulseekd` and ships the default configuration. The entrypoint copies that file to `/config/config.yaml` when the mounted file is missing, then starts the daemon with `--config`. `--version` returns the injected tag without loading config. The health endpoint is `/healthz` on port `8842`. Before distributing a release, verify image import and recreation on the target DSM version.
