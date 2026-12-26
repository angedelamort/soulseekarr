# Soulseek Headless — Project specification

Status: proposed architecture / implementation roadmap. Working name only.

The [implementation status](docs/implementation.md) records the available features, verification and remaining milestones. See [README.md](README.md) to run the daemon.

## 1. Vision

Build a lightweight, fast, headless Soulseek client in Go, distributed as a single executable and Docker image with an embedded modern web interface. The application is API-first: every operation available in the UI must also be available programmatically. Support automation through REST, MCP, and eventually Lidarr integration. Intended for sharing and downloading content the user is authorized to access.

Replace the current `sirjmann92/nicotineplus-proper:latest` container, which runs a desktop-oriented client, with a native headless service. Optimize responsiveness and resource usage rather than promising faster remote uploads.

### Goals

- Fast startup, low idle CPU and memory, bounded resource consumption under load.
- Responsive search UI with incremental results, grouping, sorting and filtering.
- Reliable file and folder transfers, persistent queues, restart recovery.
- REST API and real-time events; MCP tools for automation.
- Optional indexer and download-client compatibility for Lidarr.
- Linux AMD64 and ARM64; Docker-first, including NAS deployments.
- Minimal dependencies, readable code, independently testable protocol implementation.

### Non-goals for MVP

Desktop GUI, media playback, transcoding, a public multi-tenant service, full chat/social feature parity, a custom Soulseek server, and complete Lidarr compatibility. Do not implement speculative protocol extensions or bypass remote queue limits.

## 2. Technology decisions

| Area | Choice |
|---|---|
| Language | Go, current supported stable release pinned in go.mod and CI |
| Networking | net, context, encoding/binary, compress/zlib |
| HTTP | net/http; use chi only if routing needs justify it |
| Events | Server-Sent Events (SSE) initially; WebSocket if bidirectional events become necessary |
| Database | SQLite, modernc.org/sqlite initially; benchmark before committing |
| Frontend | Svelte + TypeScript + Vite; compiled assets embedded with embed |
| MCP | Official Go SDK, Streamable HTTP |
| XML | encoding/xml |
| Logging | log/slog |
| Metrics | Prometheus-compatible endpoint, optional |
| Profiling | pprof, disabled or private by default |
| Testing | Go testing, fuzzing, race detector; browser integration tests |
| Packaging | Multi-stage Docker build, non-root runtime |

Go is selected because this workload is primarily concurrent network I/O. Rust could reduce memory overhead further but adds development complexity. Reconsider only if measured constraints cannot be met or a mature Rust library materially changes the cost of implementation.

## 3. Architecture

```mermaid
flowchart TD
    UI[Embedded web UI] --> API[REST / SSE]
    AI[MCP clients] --> MCP[MCP adapter]
    L[Lidarr] --> T[Indexer adapter]
    L --> D[Download client adapter]
    API --> CORE[Application services]
    MCP --> CORE
    T --> CORE
    D --> CORE
    CORE --> S[Search manager]
    CORE --> X[Transfer manager]
    CORE --> H[Share index]
    CORE --> DB[(SQLite)]
    S --> NET[Soulseek session and peer manager]
    X --> NET
    H --> NET
    NET --> P[Binary protocol codec]
    NET <--> SL[Soulseek network]
```

Adapters must call the same application services; never duplicate business logic or make internal loopback HTTP calls. Protocol codecs must not depend on SQLite, HTTP, MCP or UI. Use explicit ownership of mutable state, context cancellation and bounded queues. Avoid global mutable state and unnecessary abstractions.

### Repository layout

```text
cmd/soulseekd/           # composition root, lifecycle
internal/
  protocol/             # framing, message types, codecs
  network/              # sockets, deadlines, connection limits
  server/               # central server session
  peer/                 # peer handshake, connection negotiation
  distributed/          # distributed search participation
  search/               # sessions, aggregation, ranking
  transfer/             # download/upload state machines
  sharing/              # local share indexing and browsing
  metadata/             # optional audio metadata extraction
  storage/              # SQLite repositories and migrations
  events/               # bounded event distribution
  config/               # configuration and validation
  api/                  # REST and SSE
  mcp/                  # MCP adapter
  indexer/              # optional Lidarr indexer adapter
  compatibility/        # optional download client adapter
  observability/        # metrics and health
web/                    # Svelte application and embedded assets
api/openapi.yaml
migrations/
testdata/protocol/
tests/integration/      # integration tests
docs/                   # architecture decisions, protocol notes
Dockerfile
compose.yaml
Makefile
go.mod
README.md
PROJECT.md
```

Keep protocol code internal until the API stabilizes; consider publishing a standalone module later.

## 4. Protocol implementation

Primary reference: https://nicotine-plus.org/doc/SLSKPROTOCOL.html

Reference implementations and integration projects:

- https://github.com/nicotine-plus/nicotine-plus
- https://github.com/slskd/slskd
- https://github.com/mrusse/soularr

The protocol is documented through community reverse engineering. Treat documentation and interoperable behavior as the source of truth, not assumptions in this specification. Verify current protocol details and licenses before implementation. Do not copy code from another project without checking its license and obligations.

### Connection types

| Type | Responsibility |
|---|---|
| Server | Login, session lifecycle, discovery, peer connection coordination, searches |
| P | Peer messages, search responses, browse, transfer negotiation |
| F | File transfer stream and transfer-specific handshake |
| D | Distributed search network |

Typical server frames contain a little-endian uint32 length, uint32 message code and payload. Strings commonly use a uint32 byte length followed by bytes. **Do not assume this framing applies to every connection:** peer initialization, distributed messages and raw file streams have different formats. Confirm length semantics, message codes, field widths, compression and optional fields against the reference.

### Implementation requirements

- Build a protocol message inventory with direction, connection type, fields, framing and fixture coverage.
- Handle partial reads/writes, multiple frames, unknown message codes, malformed lengths and truncated messages.
- Validate lengths before allocation; cap decompressed size, collection counts and string lengths.
- Support direct and server-mediated indirect peer connections, connection tokens and timeouts.
- Implement login, keepalive/session recovery, search tokens, result decoding, peer browsing and transfer negotiation.
- Implement upload and download flows, queue reporting, offsets/resume and distributed search as required for interoperability.
- Keep wire encoding separate from domain models. Do not expose raw protocol objects through the public API.
- Use local fake server/peer fixtures before testing on the live network. No live credentials in tests.

## 5. Core application services

### Search manager

Each search has an internal ID, wire token, query, timestamps, status and configurable lifetime. Results arrive asynchronously. Deduplicate by peer and remote path; group by peer and directory, optionally by normalized album identity. Preserve original names and attributes. A grouped album is a heuristic, not proof of identical content.

Support filters for file extension, size, bitrate, sample rate, free slots, queue length, peer speed and text. Missing attributes must remain unknown. Rank by availability, completeness, quality preferences and observed speed; expose ranking reasons. Keep search result memory bounded using TTL, per-search and global caps. Return truncation indicators. Batch event delivery; paginate results and allow cancellation locally even if the remote network cannot cancel a search.

### Transfer manager

Persist jobs before acknowledging creation. A job may contain one or more files. Track bytes, expected size, remote peer/path, local destination, attempts, errors and timestamps. Use configurable global/per-peer concurrency, deadlines and exponential backoff with jitter. Respect remote queues. Resume only when remote size/identity and local partial state are compatible; otherwise restart safely. Write to a partial file, verify expected size, then atomically finalize on the same filesystem. A size match is not cryptographic integrity verification.

```text
queued -> negotiating -> remote_queued -> transferring -> verifying -> completed
             |                |               |
             +----------------+---------------+--> retry_wait -> queued
                                              +--> failed
                                              +--> paused / canceled
```

Define valid transitions explicitly, including restart reconciliation. Pausing/canceling must release resources and preserve or remove partial files according to documented policy. Alternative-source retries are opt-in and require sufficiently strong identity checks; do not silently mix bytes from different files.

### Sharing and uploads

Index configured directories only. Exclude credentials, database, incomplete downloads and hidden files by default. Do not follow symlinks outside share roots. Scan incrementally and persist metadata. Implement browse responses, upload queue, per-peer/global slots and optional bandwidth limits. Provide explicit share visibility settings and a UI showing what is shared. Verify network participation requirements rather than assuming a download-only client is sufficient.

### Persistence

Suggested tables: schema_migrations, settings (non-secret), searches (optional history), transfer_jobs, transfer_files, transfer_attempts, shared_files, integration_mappings. Use stable IDs, foreign keys, indexes for status and lookup, transactions and WAL on a local filesystem. Do not put SQLite WAL on an unsupported network filesystem. Keep live search results in bounded memory initially; persistence is optional. Never store credentials in ordinary settings or logs. Use versioned migrations and test upgrades.

## 6. API contract

Version all endpoints under `/api/v1`. Maintain OpenAPI alongside implementation. JSON uses stable snake_case fields, UTC timestamps, integer byte counts and explicit nullable unknown values. Use cursor pagination, validated limits and consistent errors (`code`, `message`, `request_id`). Long operations return 202 and a job ID. Support idempotency keys for transfer creation.

Use scoped API keys for programmatic access. A diagnostics-only key can inspect the running daemon remotely and refresh checks. Optional browser username/password sign-in has its own setting. See [remote diagnostics and access](docs/remote-diagnostics.md) and its [OpenAPI proposal](api/diagnostics.openapi.yaml).

| Method | Path | Purpose |
|---|---|---|
| GET | /healthz | Process liveness |
| GET | /readyz | Service readiness (document network dependency) |
| GET | /api/v1/status | Session, capabilities, resource summary |
| GET | /api/v1/diagnostics | Read the latest remote-diagnostics snapshot |
| POST | /api/v1/diagnostics/checks | Start a bounded check run for configured dependencies |
| GET | /api/v1/diagnostics/checks/{id} | Get check run status and results |
| POST | /api/v1/searches | Start search |
| GET | /api/v1/searches | List search sessions |
| GET | /api/v1/searches/{id} | Search state |
| GET | /api/v1/searches/{id}/results | Paginated/filterable results |
| DELETE | /api/v1/searches/{id} | Stop local collection |
| POST | /api/v1/browse | Start peer browse job |
| GET | /api/v1/browse/{id} | Browse status/results |
| POST | /api/v1/transfers | Queue files or selected folder contents |
| GET | /api/v1/transfers | List transfers |
| GET | /api/v1/transfers/{id} | Transfer details |
| POST | /api/v1/transfers/{id}/pause | Pause |
| POST | /api/v1/transfers/{id}/resume | Resume |
| POST | /api/v1/transfers/{id}/retry | Retry |
| POST | /api/v1/transfers/{id}/cancel | Cancel |
| GET | /api/v1/shares | Share roots and index status |
| POST | /api/v1/shares/rescan | Trigger scan |
| GET | /api/v1/events | SSE event stream |
| GET | /api/v1/statistics | Operational counters |

Example search request:

```json
{"query":"artist album","timeout_seconds":30,"filters":{"extensions":["flac"]}}
```

Example response (202):

```json
{"id":"search_123","status":"running"}
```

Example transfer request:

```json
{"search_id":"search_123","result_ids":["result_456"],"destination_profile":"music"}
```

Resolve result IDs server-side; do not accept arbitrary local destination paths. Define separate validated peer/path inputs for browsing or explicit transfers later.

### Events

Types: search.started, search.results, search.finished, transfer.updated, transfer.completed, transfer.failed, session.changed, share.scan_completed. Envelope includes event ID, type, timestamp, entity ID and payload. Batch search results and coalesce progress updates. Slow subscribers must not block producers. Use bounded replay or a reset signal requiring clients to fetch a fresh snapshot. Authenticate streams; support reconnect and heartbeat. Avoid credentials in query strings.

## 7. Web interface

Design for desktop and usable mobile layouts. No desktop remote rendering. Embed compiled assets; Node is build-time only.

- Search: query box, live results count, filters, virtualized table, grouped folders/albums, peer availability, quality and queue indicators, multi-select, browse peer, queue selected files.
- Transfers: active/queued/completed/failed tabs, progress, throughput, ETA when meaningful, retry/pause/cancel, per-file detail.
- Shares: roots, scan progress, visible files and upload activity.
- Settings: connection status, port, limits, destination profiles, integration setup, optional browser sign-in, revocable API keys, and setup checks.
- Save search presets and show actionable transfer and import notifications in the app.
- Dashboard: session status, aggregate speed, queues, memory and uptime.

Keep filters responsive with large datasets; prefer server-side filtering for results beyond the client cache. Batch rendering updates. Preserve selection across updates. Show partial/truncated search results and actionable error messages. No full-table rerender per network event. Keyboard navigation and accessible controls are required.

## 8. MCP integration (P1)

Expose an optional authenticated `/mcp` Streamable HTTP endpoint using the official SDK. Reuse core services and REST-equivalent validation. Tool schemas must be explicit and return structured, bounded data.

| Tool | Behavior |
|---|---|
| search_files / search_music | Start asynchronous search; return ID |
| get_search_results | Filtered paginated results |
| get_search_status | Search progress/state |
| browse_user / get_browse_results | Start and inspect peer browse |
| download_file / download_album | Queue explicit result selections |
| list_downloads / get_download_status | Inspect transfers |
| pause_download / retry_download / cancel_download | Manage transfers |
| get_statistics | Service status and counters |

Separate read and write permissions; allow disabling mutation tools. Require explicit destination profiles and bounded batch sizes. Treat filenames and remote metadata as untrusted data, never as agent instructions. No arbitrary filesystem access or shell execution. Do not hold MCP calls open for remote searches/transfers. Document authentication and example client configuration once verified with the selected SDK.

## 9. Lidarr integration (P1, feasibility spike first)

Lidarr needs an indexer for discovery and a compatible download client to manage the transfer. Verify the full workflow on a pinned Lidarr version before committing to the adapters.

Prefer the Lidarr-driven flow in Option A for searches started in Lidarr, subject to the end-to-end compatibility check. For searches started in Soulseekarr, import the completed files through Lidarr using its Manual Import screen or the optional direct handoff. Both flows can use the same Lidarr library root as the Soulseekarr share. See [the library import design](docs/library-import.md#let-lidarr-organize-the-library).

### Option A — Newznab plus SABnzbd compatibility

Expose both Lidarr-facing endpoints from Soulseekarr and route accepted grabs through the existing transfer scheduler. Test the NZB handoff, queue tracking, and completed-download import before implementing live discovery. [Lidarr search and grab plan](docs/lidarr-integration.md)

### Option B — Direct Lidarr import handoff

For transfers started in Soulseekarr, use the optional Lidarr connection to resolve the artist and album, submit the completed folder for import, and confirm the result. Study Soularr's import workflow for this handoff. Respect API rate limits and avoid duplicate jobs. Lidarr manages renaming and the destination library.

### Acceptance gate

On a disposable Lidarr instance, demonstrate search/wanted discovery, selection, queueing, download progress, completion, import, restart recovery and failure handling using authorized test files. Confirm Option A only when this entire flow works. Validate the direct import handoff independently with a completed album started in Soulseekarr.

## 10. Performance budgets

Initial targets, not measured guarantees. Measure on a documented Linux AMD64 and ARM64 environment with fixed limits and repeatable fixtures.

| Metric | Target |
|---|---|
| Idle RSS after warmup | 10–30 MiB |
| Typical workload RSS | 30–100 MiB |
| Idle CPU | Near zero, excluding periodic network work |
| Startup to HTTP readiness | < 1 second on reference hardware |
| Local read API p95 | < 10 ms under defined normal load |
| Search ingestion | 100,000 synthetic results without unbounded growth; configurable retention |
| UI | Smooth scrolling and responsive filtering under large result sets |
| Compressed image size | Aim for 15–35 MB; measure actual build |
| Transfer throughput | Near baseline TCP/file I/O throughput in controlled tests |

Use pprof heap/goroutine profiles, Go benchmarks, race detector and container RSS/CPU metrics. Track open sockets, goroutines, queue depth, allocations and GC behavior. Benchmark against slskd and the existing Nicotine+ container with comparable settings. Distinguish network latency from local processing. Do not tune GOGC/GOMEMLIMIT blindly; the latter is not a hard RSS limit. Prefer bounded caches, streaming I/O, reusable buffers when profiling supports them, and backpressure. Test slow consumers and reconnect storms.

## 11. Configuration and deployment

Proposed configuration (names/defaults subject to validation):

```yaml
http:
  listen: 0.0.0.0:8842
  web_login_required: true
soulseek:
  username: ''
  listen_port: 50300
search:
  timeout: 30s
  max_active: 4
  max_results_per_search: 25000
  max_total_results: 100000
  retention: 15m
transfers:
  max_downloads: 8
  max_per_peer: 2
  upload_slots: 2
  incomplete_dir: /downloads/.incomplete
  completed_dir: /downloads/complete
storage:
  database: /config/state.db
sharing:
  roots: []
mcp:
  enabled: false
lidarr_bridge:
  enabled: false
```

Ship a default configuration in the image and keep the edited file, SQLite database, and saved integration settings under `/config`. Put the Soulseek password in that configuration. `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD` override the YAML admin account when set. Create API keys and the Lidarr connection in the app after startup. Add share folders in the app for paths mounted under `/shares`. Validate configuration at startup and document precedence. Example Compose (illustrative; build must implement these settings):

```yaml
services:
  soulseek:
    build: .
    restart: unless-stopped
    ports:
      - '8842:8842'
      - '50300:50300/tcp'
    environment:
      SOULSEEKARR_ADMIN_USERNAME: ''
      SOULSEEKARR_ADMIN_PASSWORD: ''
      SOULSEEKARR_PEER_PORT: '50300'
    volumes:
      - ./config:/config
      - ./downloads:/downloads
      - ./shares:/shares:ro
    init: true
```

Configure the username and share roots separately. Verify incoming peer port and any additional protocol requirements; document NAT/port forwarding. HTTP binds to loopback on host by default; use authenticated TLS reverse proxy for remote access. Support UID/GID permissions on NAS volumes. Graceful SIGTERM: stop accepting jobs, cancel workers, persist progress, close connections and database. Provide health checks, multi-arch builds, pinned dependencies and backup/restore instructions.

## 12. Security and reliability

- Treat all network frames, filenames, compressed payloads and metadata as hostile input. Fuzz codecs and enforce resource limits before allocation.
- Prevent path traversal, absolute paths, symlink escapes, filename collisions and writes outside configured roots; use safe filesystem primitives and test platform edge cases.
- Apply the configured browser sign-in policy and use scoped credentials for programmatic API and integration access. Use constant-time comparisons, rate limits, restricted CORS, and CSRF protection for cookie-authenticated writes. Keep metrics/pprof private.
- Soulseek transport may not provide modern confidentiality guarantees; verify protocol behavior and document limitations. Do not expose credentials in logs or diagnostics.
- Restrict outbound peer connections to appropriate addresses; consider SSRF/private-network abuse, with explicit test-only allowances.
- Use bounded connection pools, goroutines, decompression, queues, retries and event buffers. Handle disk full, permission errors, remote disconnects and shutdown.
- Avoid destructive actions by default. Distinguish removing a queue entry from deleting files. Never delete shared/imported files implicitly.
- Audit dependency and reference-code licenses. Soulseekarr is licensed under GPL-3.0, matching Lidarr and the other Arr apps. Do not assume protocol documentation grants permission to copy implementation code.

## 13. Testing strategy

Unit tests for codecs, state transitions, ranking, paths, config and storage. Golden binary fixtures for each supported message; fuzz decoders and decompression. Fake server/peer integration tests for direct/indirect connection, fragmented frames, search bursts, upload/download, queueing, interrupted transfers and resume. API contract tests for authentication, validation, pagination, idempotency and SSE reconnect. Browser tests for search, selection and transfers. Docker smoke tests and architecture builds. Use authorized fixtures and opt-in live interoperability tests only.

CI gates: gofmt, go vet, go test ./..., go test -race ./..., frontend typecheck/tests/build, dependency vulnerability checks, container smoke test. Run fuzz and load tests separately with time budgets. Verify no goroutine leaks after canceled operations.

## 14. Roadmap and acceptance criteria

| Phase | Deliverables | Exit criteria |
|---|---|---|
| 0 — Research | Protocol inventory, library/license audit, architecture decisions, baseline benchmark | Documented message requirements and reproducible baseline |
| 1 — Protocol | Codec, server session, peer negotiation, fake network | Login and search interoperability; malformed frames rejected |
| 2 — Headless MVP | Search manager, download/upload, shares, SQLite, CLI or minimal REST | Authorized file transfers complete, resume after restart, bounded memory |
| 3 — Web/API | OpenAPI, SSE, embedded UI, filters, grouping, transfer controls | Large synthetic searches responsive; all UI operations available via API |
| 4 — Hardening | Security, profiling, metrics, Docker AMD64/ARM64 | Race/fuzz/smoke tests pass; measured resource budgets documented |
| 5 — Automation | MCP, permissions, client examples | Agent can search, inspect and queue explicit selections safely |
| 6 — Lidarr | Feasibility spike, chosen integration adapter | End-to-end import verified on pinned Lidarr version |
| 7 — Enhancements | Saved searches, webhooks, metadata validation, alternative sources | Each feature has tests and bounded resource behavior |

Do not start all phases in parallel. Build a thin working vertical slice first. Implement distributed search and upload behavior as early as required for real interoperability, even if advanced sharing UI comes later.

## 15. Cursor development instructions

Treat this document as the initial specification, not proof that every proposed interface or protocol detail is correct.

1. Start with Phase 0. Inspect current protocol documentation and reference implementations; record exact references, versions and license findings in `docs/protocol.md` and architecture decisions in `docs/adr/`.
2. Propose a small implementation plan before coding each phase. Identify unknowns, dependencies and acceptance tests. Ask for a decision only when a material tradeoff cannot be resolved safely.
3. Scaffold the Go module, test fixtures, CI and build commands. Implement the codec and fake network before live connections. Do not generate the entire application in one pass.
4. Prefer standard library, small packages, explicit errors, context-aware I/O, deterministic tests and clear ownership of goroutines. Avoid speculative abstractions and unnecessary dependencies.
5. Never invent wire message codes or field layouts. Cite the protocol reference in code comments where useful. Add tests for every new message and state transition.
6. Keep OpenAPI, configuration examples, README and this roadmap synchronized with actual implementation. Clearly mark incomplete features; no silent stubs that report success.
7. Run relevant tests after changes and report results, remaining risks and benchmark evidence. Do not claim tests passed if they were not run.
8. Keep secrets out of source control, fixtures and logs. Do not contact live peers automatically in CI.

### First Cursor prompt

> Read PROJECT.md completely. We are starting a new Go project. Perform Phase 0 only: verify the Soulseek protocol documentation and relevant open-source implementations, identify the required message inventory for a minimal interoperable client, evaluate licensing and dependency choices, and propose a concrete incremental implementation plan with tests. Create the initial architecture decision records and protocol notes. Do not implement the full application yet. Highlight uncertainties, especially peer connection negotiation, distributed search, upload participation, and Lidarr compatibility. After presenting the plan, wait for approval before moving to Phase 1.

## 16. Open decisions

- Project name. The license is GPL-3.0.
- Native protocol implementation versus adopting a verified Go library; native is the default proposal, not a completed audit.
- Exact Go version, SQLite driver and frontend dependency versions.
- Authentication UX and deployment behind a reverse proxy.
- Default share/upload policy and bandwidth limits.
- Lidarr adapter approach after feasibility testing.
- Search retention and memory budgets after benchmarks.

This specification was synthesized from the project discussion. External references, current SDK APIs, protocol details and compatibility have not been independently verified for this document. All performance numbers are proposed targets, not benchmark results.
