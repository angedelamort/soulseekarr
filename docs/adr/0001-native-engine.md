# Native Soulseek engine

The first release uses standard-library Go for framing, sockets, compression and streaming. It keeps transfer policy, SQLite ownership, and final file paths in the application services. The protocol reference was pinned to revision `d60ffa2f26c0704852e1166dd9a395ce9cc70442`. [Protocol reference revision](https://github.com/nicotine-plus/nicotine-plus/blob/d60ffa2f26c0704852e1166dd9a395ce9cc70442/doc/SLSKPROTOCOL.md)

The documented Go alternatives remain candidates for future interoperability work. The repo records the MIT goSoulseek revision and the Unlicense soul release in [protocol.md](../protocol.md). The daemon uses no source code from either project or from Nicotine+ or slskd. No comparative throughput or RSS benchmark was performed before this choice.

| Connection | Implemented messages | Verification |
| --- | --- | --- |
| Server | 1 login, 2 listening port, 3 peer address, 18 mediated connect, 26 search, 28 status, 35 share counts, 41 relogged, 71 parent availability, 93 embedded search, 100 children policy, 102 parent candidates, 126 and 127 branch, 160 exclusions, 1001 connect failure reply | Fake server login, rejection, reconnect, token correlation, and mediated peer handshakes. Live login with the dedicated account. |
| Init | 0 firewall token, 1 connection type | Fragmented frame tests, direct and indirect fake-network connections. |
| Peer | 4 and 5 browse, 9 search replies, 36 and 37 directory browse response, 40 and 41 negotiation, 43 queue, 44 position, 46 failure, 50 denial, 51 position request | Fake peer search, browse, queue-to-transfer, and streaming. |
| File | 32-bit token and 64-bit offset followed by raw data | Interrupted stream, byte-for-byte resume, persisted local queue restart. |
| Distributed | 3 search, 4 branch level, 5 branch root | Embedded search fixture. Public parent adoption and cross-client behavior await a controlled test. |

Build and deployment use Go with a pure-Go SQLite driver and locked frontend dependencies. The runtime ships one executable.
