# Implementation status

This first release covers the Go daemon, embedded Svelte UI, REST and SSE, scoped settings and diagnostics, SQLite transfer state, the optional MCP adapter, and the Lidarr indexer and download-client bridge. [Running and configuring the daemon](../README.md)

| Area | Behavior in this release |
| --- | --- |
| Soulseek | IPv4 server sessions with reconnect, direct and mediated peer connections, public search replies and share browsing, a bounded upload queue, downloads with resume offsets, and distributed participation as a leaf. The operator can save the account and connect from Settings. Obfuscated peer connections, child relaying, and private shares are outside this implementation. |
| Downloads | Jobs contain up to 100 selected files from one peer and a configured destination. Interrupted files resume with the same peer, remote path, and expected size. The daemon never replaces an existing destination file. |
| Search and shares | Result views are bounded and page by stable revisions. The UI groups matching tracks and albums in the fetched pages using folder context and, for tracks, reported duration. Share indexes are rebuilt in memory on startup and rescan. |
| Chat | Private-message send and receive, local history and unread counts, and simulated replies in demo mode. |
| Diagnostics | Local database and folder checks, listener state, available space, share scan status, and sanitized failed transfers. Inbound reachability stays unknown until measured externally. |
| Lidarr | The optional Lidarr connection checks expected album tracks before a grab. The Newznab and SABnzbd bridge provides live discovery of single-disc FLAC and MP3 albums, durable grabs, queue status, and completed folders for Lidarr. Import completed files from Lidarr. [Bridge setup](lidarr-integration.md#setup) |
| MCP | Optional Streamable HTTP, bounded read tools, explicit write permissions, and result-ID based queueing. |
| Follow-on work | Public chat rooms, incremental persisted share scanning, observed-speed ranking, library matching, and the performance budgets in the design still need implementation or measurement. |

## Evidence

The Go fixture uses two local clients and a mock central server to exercise direct and server-mediated connections, peer browse, upload and download, reconnection, and byte-for-byte resume. A separate durable-queue test closes and reopens SQLite between downloads and verifies that a completed file is preserved. Desktop and 360 px mobile Chromium tests exercise the embedded frontend. Test credentials in fixtures are synthetic.

The standalone login-only check signed in to the public Soulseek server with the authorized test account. The transfer and upload tests use local peers. Stock Lidarr `v3.1.6.5079` imported two fixture albums, including one through a Remote Path Mapping after the first source failed. Public-network transfer, NAT reachability, Synology Container Manager import, and the Linux resource budgets still require target-environment testing. [Bridge verification](lidarr-integration.md#verification) · [Protocol design](protocol.md) · [Architecture proposal](architecture.md)

