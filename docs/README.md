# Soulseek Headless design review

This proposal builds on [PROJECT.md](../PROJECT.md). The first experience to get right is finding the right files, queueing them, and knowing what to do when a transfer stalls. The design targets local responsiveness while peer availability, remote queues, and network throughput remain outside the app’s control.

| Document | What to review |
| --- | --- |
| [UI/UX design](ui-ux.md) | Track and album discovery, transfer workflows, desktop and mobile layouts, and direct messaging. |
| [Architecture](architecture.md) | Go service boundaries, live result delivery, durable transfers, deployment, and the first implementation milestones. |
| [Protocol and dependency notes](protocol.md) | Documented protocol behavior, Go library candidates, and the tests needed to choose an engine. |
| [Synology deployment](../deploy/synology/README.md) | Private GitHub release archives, AMD64 and ARM64 selection, and Container Manager project setup. |
| [Library import](library-import.md) | Move and rename completed music into an organized share with Lidarr or MusicBrainz-assisted matching. |
| [Lidarr search and grab plan](lidarr-integration.md) | Find, grab, track, and import Soulseek releases from inside Lidarr. |
| [Remote diagnostics and access](remote-diagnostics.md) | Synology setup checks, diagnostics API keys, and optional browser sign-in. |

The [implementation status](implementation.md) records what is available and what was verified. The [root README](../README.md) explains how to build and run the daemon.

## Screen concepts

[Search mockup](mockups/search.png) · [Transfers mockup](mockups/transfers.png) · [Image generation prompts](mockups/README.md)

[![Search mockup with grouped results, an expanded folder, and a sticky queue action](mockups/search.png)](mockups/search.png)

## Decisions to review together

1. **Start on Search.** Give Search, Transfers, Shares, and Settings top-level navigation. Put diagnostics in Settings and current connection status in the app shell.
2. **Group likely music matches for comparison.** Start with grouped tracks, expand to compare sources by availability and speed, or explore the peer’s original folder tree. [Search design](ui-ux.md#finding-tracks-and-related-files)
3. **Keep the list steady while you work.** Offer a “Show new results” action when a live update would move a focused row, change an active selection, or disturb a scrolled list.
4. **Test Go engines before committing.** Compare existing Go libraries against the same fake-peer fixtures. Choose an implementation after checking cancellation, resume, resource limits, and licensing.
5. **Decide when direct messages should ship.** Start with a peer action and an inbox. Include it in the first release if contacting peers is necessary for everyday use. [Messaging design](ui-ux.md#messages)
6. **Use one library for both search flows.** For Lidarr-driven searches, prove the Newznab and SABnzbd workflow. For searches started in Soulseekarr, import completed downloads through Lidarr into the same shared library. [Library import](library-import.md)

## Agreed additions

| Area | Design |
| --- | --- |
| Search and queue | Mark sources **Already queued** and link to the job. Show **In library** when we can identify the local release and account for the requested tracks. Keep uncertain matches visible for comparison. |
| Album recovery | Carry the chosen edition through the transfer. Offer **Retry failed files** and, when the missing track is known, **Find missing track** from the job. |
| Import and share status | Extend **Needs attention** to blocked imports. A finished transfer should show whether the files are downloaded, imported, and indexed for sharing, with the next available action. |
| Synology setup and storage | Check credentials, folder access, and free space from Settings or remotely with a diagnostics API key. Make partial-file cleanup an explicit action scoped to canceled jobs. |
| Access | Make username and password sign-in optional for the browser. Give remote diagnostic clients their own revocable key. |
| Saved searches and notifications | Save reusable search presets, and surface changes that need action in an in-app inbox. |

The first test of everyday use should include one slow or incomplete album, one failed import, and a remote diagnostic check alongside the successful download path.

The screen concepts use fictional sample data. Architecture decisions and performance targets are proposals awaiting implementation and measurement.
