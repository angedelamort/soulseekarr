# Architecture proposal

## Runtime and ownership

Run a single Go daemon with an embedded Svelte and TypeScript frontend. The first deployment target is a single operator on Linux AMD64 or ARM64, typically with Docker on a NAS or home server. Keep the UI and API available while Soulseek reconnects so the operator can see history and manage the local queue.

```mermaid
flowchart LR
    UI[Embedded web UI] --> API[REST and SSE]
    MCP[Optional MCP adapter] --> App[Application services]
    Lidarr[Lidarr] --> Adapters[Newznab and SABnzbd adapters]
    Adapters --> App
    App -->|Optional manual import handoff| Lidarr
    API --> App
    App --> Search[Search and peer browse]
    App --> Transfers[Transfer scheduler]
    App --> Shares[Share index]
    Search --> Engine[Soulseek engine]
    Transfers --> Engine
    Shares <--> Engine
    Transfers --> DB[(SQLite)]
    Shares --> DB
    Transfers --> Files[Partial and completed files]
    App --> Events[Bounded event feed]
    Events --> API
    Engine <--> Network[Soulseek server and peers]
```

| Component | Owns |
| --- | --- |
| HTTP and integration adapters | Authentication, request validation, DTOs, and delivery. The browser and future MCP and Lidarr clients share the same application operations and rules. |
| Search and browse | Search lifetimes, bounded result ingestion, stable IDs, grouping, filters, and ranking. Browse jobs have their own timeout and result cap. |
| Transfers | Scheduling, durable job and file state, retry policy, progress, and finalization. Workers are limited globally and per peer. |
| Shares | Configured roots, indexed files, visibility and scan state. Uploads open only files that still resolve within an allowed root. |
| Soulseek engine | Server session, peer negotiations, distributed participation, wire messages, network deadlines, and bounded socket and decoder work. It exchanges normalized data with application services. |

Use the package areas in [PROJECT.md](../PROJECT.md#repository-layout) as a map. Create packages as the first slice needs them. Place the fake at the engine boundary so REST and UI development can run against deterministic data before the production engine is selected. Keep network and disk I/O outside search-state locks and database transactions. The engine evaluation is described in [protocol.md](protocol.md).

## Search from peer to screen

1. `POST /api/v1/searches` accepts a query and returns a search ID immediately. The engine maps the search to a wire token. Changes to local result filters leave the network query running.
2. Normalize accepted results and deduplicate on peer identity and exact remote path. Keep the full remote path for protocol use. Group by peer and remote parent directory, retaining unknown audio and availability attributes as unknown. One folder can contain a mix of formats. Recommended source order uses reported slot availability, queue length for waiting peers, speed, and a stable ID tie-breaker. Expose the factors and keep missing values last for the relevant sort.
3. Keep search results and peer-browse contents in memory. Enforce deadlines, expiry, per-search and global record limits, a retained-byte budget for strings and indexes, and bounded ingestion queues. Mark the result set partial if it reaches a cap or drops incoming work. Preserve admitted IDs until expiry so an existing selection can still resolve. Stop detaches local collection and ignores late replies.
4. Return a bounded page of grouped results and an opaque cursor. Bind cursors to search ID, filter, sort, and an accepted-result watermark. Keep admitted records immutable during the search lifetime so later arrivals cannot change pages within a view. Folder expansion uses the same watermark and sends a bounded page of matching file IDs. Cache only bounded query work if profiling calls for it.
5. Coalesce result notifications into revision updates, initially up to four times per second per search. REST supplies the rows. The client refreshes the visible window while idle, preserves the current view while the operator interacts with it, and offers a refresh when newer revisions are available. Keep a bounded client page cache and virtualize long lists. Discard responses from superseded search or filter requests.

The results endpoint should report the view revision, matching counts, collection state, and any partial reason. An expired view or search gets an explicit error the UI can recover from by refreshing or rerunning the query. Rank and file counts reflect the displayed view. A folder label represents files visible in that view unless the operator explicitly opens peer browse and selects files there.

### Track and album grouping

Soulseek search replies contain remote paths, byte counts, and optional audio attributes such as duration and bitrate. The documented reply has no CRC or content hash, so source grouping uses available metadata. Equal byte counts can help rank candidates for review. A local SHA-256 calculated after download can identify byte-identical local files if exact duplicate detection is added later. [Search response fields](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#filesearchresponse) · [File attributes](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#file-attribute-types)

- Keep the underlying result ID per peer and exact path. Build a bounded grouping index over conservative normalized titles and supporting artist or release context inferred from paths. Strip track numbering for comparison while retaining original names. Use duration when present, keep distinct edition and version cues, and show a short reason on likely matches. Sparse metadata stays ungrouped when there is insufficient evidence.
- Group likely copies for discovery within a track or edition view. Preserve format, size, and quality differences when showing sources. Matching filenames, sizes and reported audio attributes are signals of similarity. Keep each underlying peer and file selection intact so the user can inspect its path or choose another source.
- Rank with the availability and speed in search replies. Store a bounded, expiring summary of recent download rates measured during actual transfers, excluding idle remote queue time. Prefer a sufficiently recent observed rate and fall back to reported speed. Include the speed source in the result, and apply changes through the existing view revision rules. Search and sort use these inputs without initiating peer probes. [Soulseek search response fields](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#filesearchresponse)
- Build album candidates from a specific peer and directory. Use a bounded folder request on demand to supplement search matches. Keep disc structure and editions, and compare candidate track lists within a likely release. Track whether counts come from search, folder inspection, or a reliable edition track list. Treat unverifiable completeness as unknown. [Folder contents response](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#foldercontentsresponse)
- Give each view the same revision and pagination guarantees as folder results. Group rows carry source references and version details. Queue creation still resolves explicit file IDs from one selected source for a track or album. Similarity has no role in transfer resume or source substitution. Test grouping with inconsistent names, missing durations, live versions, compilations, and incomplete multidisc releases.

## Transfer and restart behavior

- Accept a destination profile and a bounded explicit selection of file IDs from a search or browse job. Resolve IDs server-side. Insert the job, file rows, and scoped idempotency key in one transaction before returning `202`. On a retry with the same key and payload, return the recorded job even if the search has expired. Reject reuse of the key with a different payload.
- Give each file one active attempt at a time. Persist meaningful transitions and coarse progress checkpoints. Coalesce byte-level updates for display. A job summarizes its files and preserves completed files when another file needs a retry. Use bounded backoff for transient failures. A remote queue consumes bounded bookkeeping and releases its active streaming slot while it waits.
- Record job origin, destination and selected edition and track IDs when available. Check for active jobs with the same peer, path and destination at queue time, including concurrent submissions. Track-level retry should skip completed files. A user-selected replacement from another peer starts a new file attempt from zero bytes.
- Check the download or import destination’s available space against known remaining bytes and a configurable free-space reserve before starting writes. Recheck during long jobs and account for concurrent writers. Persist an actionable low-space state and retain partials for retry. Allow explicit discard of only app-owned partials associated with canceled jobs, and reconcile the file state after cleanup.
- Pause and cancel persist operator intent and interrupt or release the active attempt. Workers check that their attempt is still current before publishing state or finalizing a file. Pause preserves partial bytes for resume. Cancel leaves completed files and partial data in place. Any future partial-file cleanup needs its own explicit action.
- Stage each partial on the destination filesystem. Reserve a collision-safe final name, record finalization intent, verify expected size when known, then publish with a same-filesystem, no-replace finalization step. Mark complete after publication. On startup reconcile finalizing rows against the recorded staging identity and final path. If publication cannot be established safely, surface the conflict for review. File size alone cannot prove identity or integrity.
- Reconcile unfinished attempts before admitting workers after restart. Resume from the actual partial length only when the stored source, the newly negotiated file description, and the partial state agree. Start again safely when resume is ambiguous. Preserve paused, canceled, and completed states. A peer queue position may change on reconnect, so surface it only when reported.

Keep durable intent, attempts, share metadata, and non-secret configuration in SQLite with migrations. Use a local disk or local Docker volume for the WAL database, including on NAS deployments. Put media on its chosen volume and verify the staging and completed paths support same-filesystem finalization. Benchmark the proposed pure-Go SQLite driver with the actual workload. [SQLite WAL documentation](https://www.sqlite.org/wal.html)

Library import begins after transfer finalization and records its own status. Each library root has one organizer, and each job has one import owner. Jobs started by Lidarr complete through its download-client flow. Soulseekarr-managed jobs can use an explicit handoff or a configured import profile. Use the recorded job origin on retry and restart. Share only configured library roots and refresh their index when organized files appear. [Library import design](library-import.md)

## HTTP, live events, and deployment

- Carry forward `/api/v1` and the OpenAPI contract in [PROJECT.md](../PROJECT.md#6-api-contract). Add explicit reads for settings, destination profiles, indexed share contents and upload activity where the base endpoints lack them. Define login/logout, browse-origin transfer selections, the grouped results payload, and the event resync contract before building their screens.
- Keep one authenticated SSE connection per browser tab. Subscribe before loading REST snapshots. Events carry a stream instance, monotonic event ID, entity ID, and revision. On reconnect, replay retained events after the last ID. If the buffer has rolled over or the daemon restarted, send a reset and refetch current state. Coalesce updates that arrive during a fetch and revalidate affected views afterward. Use bounded buffers, disconnect slow readers, and use heartbeats to keep intermediaries from timing out an idle stream. [MDN SSE guide](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events)
- Use same-origin browser sessions in both browser sign-in modes and scoped API keys for programmatic callers. Browser sign-in defaults to enabled and can be changed in Settings. The session policy and key permissions are checked independently. Protect cookie-authenticated writes against CSRF in both modes. Use host-loopback publishing by default and HTTPS for remote requests. [Remote diagnostics and access](remote-diagnostics.md)
- Collect bounded diagnostic results in the daemon. The UI and authenticated diagnostics API share this service. Allow a diagnostics key to run checks of configured dependencies and read snapshots, with operator permissions required for changes to settings, media, or jobs. [Diagnostics OpenAPI contract](../api/diagnostics.openapi.yaml)
- Persist named search presets and a bounded in-app notification inbox. Reuse the search service when running a preset and notify on transitions into an actionable failure state, grouped by job and issue.
- Expose operator-only Lidarr connection settings and a read-only connection test through the app API. The Go adapter calls Lidarr’s system status and root folder API with `X-Api-Key`. Store a key entered in Settings in an owner-only credential file on persistent app storage, or use a mounted secret. Return only key presence and configuration status in settings reads. Keep the saved connection versioned so import jobs can detect a change of server or root before issuing a write. [Lidarr API](https://lidarr.audio/docs/api/)
- Readiness means migrations and restart reconciliation have completed and the local API can serve. Connection state is separate. Stop new work on shutdown, cancel workers within a deadline, and close sockets and storage cleanly. Restrict share and download I/O to configured roots, including when peer paths or filesystem entries change during a transfer.
- Distribute single-architecture Docker archives for Linux AMD64 and ARM64 through private GitHub Releases. Each build has a versioned archive and a `latest` archive for Synology imports. Use the same non-root runtime layout on both architectures and keep state on persistent NAS-local mounts. [Synology deployment and release contract](../deploy/synology/README.md)

## Implementation order

| Milestone | Demonstration |
| --- | --- |
| 1. Protocol and go/no-go tests | Pin the references and library revisions. Verify login/search, direct and mediated peer connections, download and resume using a fake network. Compare candidate resource bounds and required work. Capture a baseline on the current Nicotine+ container. |
| 2. First usable path | Run Search → select one folder → queue → progress → restart against fake peers, through the embedded UI and real REST/SSE/SQLite stack. Verify lost-response retries create one job. Exercise cancel, pause and resume, and a restart during finalization. |
| 3. Interoperable MVP | Pass authorized interoperability checks for browse, upload, distributed search and incoming peer reachability as required. Add Tracks and Albums, per-file recovery, setup checks and their diagnostics API. Verify optional browser sign-in, mobile and keyboard flows, and package Linux AMD64 and ARM64 Docker builds. |
| 4. Library import and automation | Validate Lidarr-driven Newznab search, SABnzbd submission, and completed-download import on a pinned Lidarr instance. Test manual-folder import and the optional API handoff for searches started in Soulseekarr. Add the built-in importer and authenticated MCP over the same services. [Lidarr search and grab plan](lidarr-integration.md) · [Library import design](library-import.md) |

Direct messaging is a proposed follow-on to the core search and transfer flow. It needs a verified engine interface for private send, receive, acknowledgment, and reconnect handling, plus authenticated REST/SSE access for the inbox and composer. [Private messages and acknowledgments](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#messageuser)

## Performance review

Measure with a fixed query fixture and controlled peer and disk conditions. Include duplicate and bursty results, simultaneous search and streaming transfers, a slow SSE subscriber, and a reconnect after the replay buffer has rolled over. Record hardware, container settings, browser, result limits and versions.

| Signal | Initial check |
| --- | --- |
| Daemon startup and idle | Aim for HTTP readiness under 1 second and 10–30 MiB idle RSS after warmup. Capture the same signals for the existing Nicotine+ container on the same host. |
| Search under load | Feed 100,000 synthetic results through configured limits. Record RSS, retained results, dropped input, time to first visible result after ingestion, and filter time. Verify memory settles after expiry. |
| Interaction latency | Target visible search-submit feedback within 100 ms and a settled filter page within 300 ms on the reference test host with the large fixture. Measure keyboard and pointer behavior during an active burst. |
| Disk and network | Compare controlled transfer throughput with direct TCP and disk I/O on the same host. Record failures and restart recovery along with throughput. |

These are proposed checks and budgets. The existing container, peer interoperability, and app performance still need to be measured.
