# Protocol and dependency notes

Reviewed 2026-12-14 for the architecture proposal. These notes identify dependencies and test cases for the first implementation. The sources describe expected behavior. Interoperability and load testing remain open.

## What the engine needs to handle

The [engine decision and message inventory](adr/0001-native-engine.md) document the implemented subset, the reference revision, and the fixtures used to test it.

The Nicotine+ protocol guide is reverse-engineered and recommends using an existing engine where feasible. It documents server messages, peer initialization and messages, file connections, and distributed messages separately. Use its revision history to pin the source used by the eventual fixture inventory. [Protocol guide](https://nicotine-plus.org/doc/SLSKPROTOCOL.html) · [Guide revision history](https://github.com/nicotine-plus/nicotine-plus/commits/master/doc/SLSKPROTOCOL.md)

| Surface | First capability to prove | Fixture or observation |
| --- | --- | --- |
| Central server | Login and rejection, port advertisement, session recovery, query token correlation, peer discovery, and mediated connections. | A fake server rejects one login, disconnects a successful session, and subsequently accepts a search with a fresh token. |
| Peer initialization and `P` connections | Direct and server-mediated negotiation, grouped search replies, browse, transfer requests and queue/error responses. | Cover direct success, mediated success after direct failure, simultaneous attempts for one peer, early cancellation, bounded browse responses, and a queued request that later starts. |
| `F` connections | Transfer-token association, offset handling, and bounded file streaming. | Interrupt a known test file mid-stream, resume with a valid offset, and compare end-to-end bytes. Also exercise incompatible size, short reads, and already finalized files. |
| `D` connections and embedded distributed messages | Parent/child lifecycle and participation needed for interoperable searches and sharing. | Exercise direct parent data, server-embedded search traffic, and parent loss. Verify which branches and publication messages the client must support with a pinned reference implementation. |
| Upload and browsing | Publish the configured share index and honor upload slots, requests, and queue reports. | A controlled peer can browse and download an authorized file. Confirm responses when a file is gone, a share is excluded, and the upload queue is full. |

The guide describes `PeerInit` for a direct connection and the server-mediated `ConnectToPeer` / `PierceFireWall` path. It also distinguishes the peer control messages from the file stream, where `FileOffset` supports restart from a prior offset. Cover both documented request patterns before choosing upload compatibility behavior. [Peer initialization](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#peer-init-messages) · [Peer messages](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#peer-messages) · [File messages](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#file-messages)

## Dependency candidates

| Candidate or reference | Evidence | What to check |
| --- | --- | --- |
| `llehouerou/gosoulseek` | Go client and codec. The inspected revision is `eb64817d89a1`, listed as MIT by pkg.go.dev. [Client package](https://pkg.go.dev/github.com/llehouerou/gosoulseek@v0.0.0-20251204100304-eb64817d89a1/client) | Run the same direct and mediated transfer fixtures. Inspect resume and cancellation APIs, partial-file ownership, and whether queue and decoder limits can be enforced at the required boundaries. |
| `bh90210/soul` | Go codecs and client, listed as Unlicense at `v1.1.0`. The repo documents sharing support and lists outstanding upload and folder-response work. [Tagged package](https://pkg.go.dev/github.com/bh90210/soul@v1.1.0) · [Upstream README](https://github.com/bh90210/soul#readme) | Evaluate codec-only and full-client use independently. Confirm what ships in the tested revision and how much lifecycle work the daemon would own. |
| Nicotine+ and slskd | Established behavior references and benchmark candidates. Their repositories list GPL-3.0 and AGPL-3.0 respectively. [Nicotine+](https://github.com/nicotine-plus/nicotine-plus) · [slskd](https://github.com/slskd/slskd) | Record the releases or commit SHAs used in comparisons. Review dependency and source licenses before reuse or distribution. |

Adopt an existing Go engine if it passes the fixtures and leaves transfer policy, persistence, and destination ownership in the application. If only its codec is suitable, use the codec with project-owned session logic. Build the missing protocol pieces if the available libraries fail the compatibility or resource requirements.

## Before the first live trial

1. Record the exact reference revision and, for each message used, the connection class, direction, frame layout, optional fields, state transitions, and golden fixture. Record observed differences as they are found.
2. Run deterministic fake-network tests for fragmented input, legitimate unknown messages, malformed input, oversized data, disconnects, canceled work, and restart. Verify frame, decoded data, connection, and queue bounds before accepting traffic from peers.
3. Use a small controlled interoperability run with authorized fixtures and known peers. Validate the inbound port and NAT behavior, distributed search and upload participation, and resume on at least two independent clients before declaring the corresponding capability ready.
4. Publish the engine choice with the tested revision, measured resource usage, compatibility gaps, and license review status.
