# UI and UX proposal

Open directly to Search when browser sign-in is disabled. Otherwise show the username and password prompt first. A first-time user should be able to compare sources, see exactly which files will be transferred, and queue them from that screen. During a transfer, the operator should be able to tell who or what is holding it up and what action is available.

## Navigation

| Page | What belongs there |
| --- | --- |
| **Search** | Query, Tracks, Albums, and Files views, filters, peer browse, and queueing. Returning from another page restores the current search, scroll anchor, and selection while the results are retained. |
| **Transfers** | Downloads in Active, Queued, Completed, and Needs attention. Select a job to inspect files and controls. |
| **Shares** | Configured roots, visibility, indexed files, last scan, rescan, and uploads. |
| **Settings** | Connection and port status, configured limits, destination profiles, and diagnostics. **Access** manages browser sign-in and API keys. **Integrations → Lidarr** manages the optional connection and import defaults. |

The app shell has a single Soulseek connection indicator. If live updates between the browser and daemon also drop, show a separate “Reconnecting to app” notice with the last known screen still visible. This gives the operator a way to distinguish a local connection problem from a Soulseek outage.

## Search

![Desktop Search concept with grouped results, an expanded folder, and a sticky selection bar](mockups/search.png)

The mockup shows the folder-first Files view. Track and album grouping use the same search, filters, and selection bar.

1. **Search.** Put the query input first, with an Enter-to-submit action. Acknowledge submission immediately and show the collecting state with a local Stop action. Render the first batch as soon as it arrives and update the folder and file counts in batches.
2. **Compare.** Show folders by peer and remote directory, with name, format, reported availability and size. Use Format and Availability as quick filters. Put text match, size, bitrate, sample rate, queue length, and peer speed in Filters. Display active filters and a one-step reset. Default to Recommended, with options for availability, size, and name. Keep unknown metadata visibly distinct from zero and explain the ranking in the sort control.
3. **Inspect and select.** Use the chevron to expand matching tracks and a separate checkbox to select. Show the match count if a filter hides files. A folder check captures the matching file IDs in that view. Offer “Browse peer” to inspect additional files in a peer directory. Display availability as “Free slot”, “Queue reported · 3”, or “Unknown”. A peer’s reported queue length is a search-time observation. An individual job can show its position later if the peer reports it.
4. **Queue.** A sticky bar provides the exact file count, known total size, destination profile, and “Queue 8 files” action. If some sizes are unknown, label the known subtotal. Show how many selected files are hidden when filters change, with a way to review or remove them. On success, show “8 files queued” and “View transfer”. Keep the results and allow the operator to continue searching. On failure, retain the selection and explain what needs to change.

**Live results.** Refresh the list automatically while the operator is at the top with no result-row focus or selection. While they scroll, navigate rows, or select files, keep row order and selection stable. Offer “Show new results” with the pending count when it is known. Applying it preserves focused and selected IDs and the scroll anchor where possible. Explicit filter or sort changes rebuild the view and keep the selected file IDs. New files never silently join a previous selection.

Save a named preset from the current query, filters, sort, and view. Selecting a preset restores those options and lets the user start the search with one action. Keep the preset picker beside the search field.

| State | What the operator sees |
| --- | --- |
| Searching, no results yet | “Looking for files…” with Stop. |
| Search finished with zero results | “No results found” with the query still editable. |
| Results hidden by filters | “No matches for these filters” with a Clear filters action. |
| Capacity reached or results dropped | “Partial results” and a reason where available. Prompt the operator to narrow the query if the cap was reached. |
| Soulseek offline or connection lost mid-search | “Soulseek offline” with a link to connection status. Preserve received rows and show cached results as partial if collection was interrupted. |
| Search expired | “These results have expired” with a rerun action that keeps the query and filters. Require a fresh selection from the new result set. |

### Finding tracks and related files

Add a compact **Tracks / Albums / Files** switch above the results. Open music search in the grouped Tracks view on first use and remember the operator’s last chosen view. Switching views reuses the search already in progress.

- **Tracks** brings likely copies into one expandable row. For example, “Meridian · Juniper Static” can show “4 sources”. Count distinct peers, and show format variants within the expanded row so the operator can compare the FLAC and MP3 offers. Keep live versions, remixes, and known remasters visible as distinct versions. Leave ambiguous matches in their own rows. The queue action shows exactly which source will be used.
- **View album** opens the track’s containing release candidate with its numbered tracks in order. A track can appear under several albums or compilations. Show those contexts on the individual sources. If the search matched only part of a folder, offer **Inspect folder** to load the rest from that peer.
- **Files** keeps individual search matches visible with their exact names and remote folders. **Browse peer** opens the original share as a folder tree with breadcrumbs and an optional **Music only** filter. Use **All files** to see artwork, cue sheets, and the rest of the share. When opened from a result, start in that result’s folder and let the operator navigate up.

### Comparing sources

Expand a result to compare peer, format, size, slot availability, queue length, and speed. **Recommended** puts peers reporting a free slot first, then compares queue lengths for waiting peers and uses speed to break ties. **Fastest** and **Shortest queue** give the operator control when those matter more. Show unknown values explicitly and keep them out of the top ranks for the corresponding sort.

Label a peer’s reported upload speed **Reported speed**. When recent transfers on this installation provide a usable sample, prefer it in the sort and label it **Observed speed**. Keep peer ping out of the primary results. The documented search reply already supplies slot availability, queue length, and upload speed. Refresh the ranking in batches alongside the existing live-result behavior. [Soulseek search response fields](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#filesearchresponse)

### Finding an album

Give a likely album one expandable row with a summary such as “Night Atlas · Juniper Static · 2 editions · 3 sources”. Show distinguishable editions such as Standard and Deluxe separately within that row. Within an edition, compare sources by peer, track list, format, and reported availability. Show separately numbered discs when their relationship is evident. Where album identity is unclear, keep the folder as its own candidate.

Label what the app has actually seen. Use “6 matching tracks” for a search result and “8 tracks in folder” after inspecting the peer folder. Show “8 of 8 expected tracks” only when a reliable track list for that exact edition has been matched. Show any missing tracks when that list is known. Keep artwork and other extras separately selectable. The default queue action uses one selected source and previews its exact files.

Before queueing, show **Already queued** with a job link for exact source and destination matches. When reliable release and track IDs match the local library, show **In library** or a count such as **6 of 8 in library**. Put likely matches in the details so an edition or quality upgrade is still easy to choose.

## Transfers

![Desktop Transfers concept showing an active download, a Pause action, and per-file details](mockups/transfers.png)

Use one row per job. A row presents title, peer, current state, progress, and its most useful action. Open a detail panel for destination, per-file progress, attempts, and secondary actions. Put download throughput in the header while there is active traffic. Show ETA only after there is a steady rate and a known total.

| View | States and actions |
| --- | --- |
| **Active** | Connecting to peer, Downloading, or Finalizing. Show Pause during connection or download when available. Let a finalizing file finish safely. |
| **Queued** | Queued locally, Waiting on peer, Waiting to retry, or Paused. Show peer-reported position when available, next retry time for backoff, and Resume for paused jobs. |
| **Completed** | Finished jobs with destination, finish time, and file summary. Canceled jobs remain accessible through a history filter with their own status. |
| **Needs attention** | Failed downloads and blocked library imports with an applicable action. Show the affected stage and use a specific reason such as “Lidarr cannot see the completed folder” with a link to the path settings. |

Bulk controls can follow once the single-job flow is clear. Keep Cancel in the detail panel or overflow menu and state that partial files are kept. Support a direct link to a transfer so the Search success action opens the correct job. Keep focus near the current job if a live state transition moves it to another view and announce where it moved.

For configured library profiles, a finished transfer shows **Import to library** or its current import status. If a match needs review, show the proposed edition and destination paths in the transfer detail so the user can resolve it without leaving the job. [Library import flow](library-import.md#what-it-looks-like-in-the-app)

Show the selected edition in transfer details. If one file fails after seven finish, show **7 of 8 downloaded** and **Retry failed files**. For a known missing track, offer **Find missing track** with artist, album, and title prefilled. Show the candidate’s edition and source before starting a replacement download.

Use an in-app notification inbox for jobs that first need attention, such as a failed file, an import match that needs review, or a full download volume. A notification opens the affected transfer or setup check. Combine repeated updates about the same issue into one item.

## Shares and setup

- Show a first-run checklist only while something blocks core use. Missing Soulseek credentials lead to connection setup. Missing destination configuration leaves search available and links from the disabled Queue action to the deployment setting. Share setup is discoverable under Shares.
- Add **Check setup** in Settings. Check Soulseek connection, whether the app can write to its data and download paths, read the configured share, and how much space the download volume has. Show the peer listener state, with external reachability shown as unknown until verified. Keep optional Lidarr path checks in its integration panel.
- Show low-space jobs in **Needs attention** with the affected volume. For canceled jobs, let the operator review the app-owned partial files and their sizes before choosing **Discard partial files**.
- For each share root, show its visibility, scan state, last successful scan, file count, and a preview of what peers can see. For an empty setup, say “No folders shared” and show how to add a root. If a scan fails, identify the affected root and allow rescan after the operator fixes it.
- Keep downloads, uploads, and indexing visibly distinct. Shares shows outgoing uploads and share scans. Transfers opens on downloads. Settings contains diagnostic details such as uptime, memory, and incoming connection status when known.

### Browser sign-in and API keys

Under **Settings → Access**, **Require sign-in** controls the opening screen. Show the username and password fields when enabling it. When disabled, tell the operator that anyone who can reach the UI can use it, and open straight to Search. In the same settings area, **Create API key → Diagnostics only** generates a revocable key for remote checks. Show it once with a copy action and an example request. [Remote diagnostics and access](remote-diagnostics.md)

### Connecting Lidarr in Settings

Use this optional connection for **Import with Lidarr** on a transfer started in Soulseekarr. For searches started in Lidarr, set up the bridge's Newznab and SABnzbd entries in Lidarr. [Both paths into the library](library-import.md#let-lidarr-organize-the-library) · [Bridge setup](lidarr-integration.md#setup)

1. Open **Settings → Integrations → Lidarr** and enter the **Lidarr URL** and **API key**. On a shared Docker network the URL could be `http://lidarr:8686`. Use the address reachable from the Soulseekarr container. The key comes from Lidarr’s **Settings → General** and appears as **Key saved** after setup. [Lidarr General settings](https://github.com/Servarr/Wiki/blob/master/lidarr/settings.md#security)
2. **Test connection** checks the API and shows the Lidarr version. After a successful test, choose a **Library root** from Lidarr’s list and see the default profiles for new artists. If the containers see completed downloads at different paths, show a **Download path in Lidarr** field beside the Soulseekarr path.
3. **Save connection** makes Lidarr available as an import destination. Show connection and path check results independently, with actionable messages such as **API key rejected**, **No library root configured in Lidarr**, or **Lidarr cannot see the completed-download folder**. Enable **Automatically import completed downloads** by choice once the paths and import flow have been verified.

The transfer’s import screen shows whether the album artist is already in Lidarr. For an existing artist, show the actual library destination and **Import with Lidarr**. For a missing artist, show the matched artist, root, and profiles with **Add artist and import**. If the match is ambiguous, let the user pick the artist and release first. [Artist matching and handoff](library-import.md#artist-setup-before-import)

## Messages

The first mockups focus on searching and queueing. A proposed follow-on adds direct messages because they are useful when asking a peer about a release, share access, or a stalled transfer. Start with a **Message peer** action in source details, peer browse, and transfer details. Give incoming messages a **Messages** inbox with an unread count. Open the conversation in a desktop side panel or a full-screen mobile view, with a way back to the original task.

The first messaging design covers a text conversation, unread state, and send failures. Public rooms come later if they are part of the workflow the project needs to support. [Soulseek private message protocol](https://nicotine-plus.org/doc/SLSKPROTOCOL.html#messageuser)

## Layout and accessibility

- **Desktop.** Use a slim labeled sidebar, a full-width results table with sticky column labels, and a dismissible transfer detail panel. Keep the queue bar above the bottom edge with room for the last result to scroll clear of it. Put filters and sort near the results they affect.
- **Mobile.** Use labeled bottom navigation, stacked two-line result rows, a filter sheet, and a full-screen folder or transfer detail route with Back. Keep name, format, availability, and selection visible without horizontal scrolling. The queue bar stays above bottom navigation and includes the selected count and action. Destination selection and the size summary can open in the bar’s review sheet.
- **Keyboard and screen readers.** Label checkboxes by file or folder, provide expanded and mixed-selection states, and make row and track actions keyboard reachable. Return focus to the control that opened a sheet. Use a polite status region for search completion and queue confirmation, with throttled count announcements during result bursts. Test virtualized lists with keyboard and screen readers and provide a paged presentation if needed.
- **Visual design.** Start with charcoal canvas `#14161A`, raised surface `#1D2026`, text `#F3F1ED`, muted text `#A9B1BD`, primary amber `#F3C770`, and positive mint `#8BE0B4`. Use Instrument Sans or the system sans-serif, with tabular figures for progress and sizes. Use a subdued active nav state and reserve the solid amber fill for the main action. Status uses words and icons as well as color. Verify WCAG 2.2 AA contrast, focus visibility and reflow, and aim for 44 px touch targets on mobile. [WCAG 2.2](https://www.w3.org/TR/WCAG22/)

The mockups show layout and visual direction. Use the interaction rules here for exact copy, selection behavior, and state labels.

## Review scenarios

| Scenario | What success looks like |
| --- | --- |
| Find a folder and queue it | From Search, find the fictional “Night Atlas” folder, compare peer availability, inspect the matching files, and queue to Music. The confirmation identifies the new transfer. |
| Find related tracks | Expand “Meridian”, compare sources and a separately labeled live version, then open its album to find adjacent tracks that the original query missed. |
| Compare sources or explore a peer | Start with one grouped track row, expand its sources, and compare a slower free slot against a faster queued peer. Open the chosen peer’s folder, switch between Music only and All files, and return with the search selection intact. |
| Compare album editions | Compare Standard and Deluxe sources for “Night Atlas”. Distinguish search matches from inspected folder contents and queue a single source. |
| Find a release already owned or queued | Show the existing job for an exact queued source. Show owned tracks for a reliable library match while keeping a different edition selectable. |
| Recover an incomplete album | Retry one failed track while preserving seven completed files, then confirm the intended edition before importing. |
| Diagnose the Synology remotely | Use a diagnostics key from another machine. See whether a job is blocked by disk space, a missing mount, or Lidarr. A retry or settings change still requires operator permissions. |
| Use the app with or without browser sign-in | Load Search directly with sign-in off, then enable sign-in and verify that a fresh browser prompts for a username and password. The same diagnostics key still works. |
| Select during a burst | With new rows arriving, select a folder with the keyboard, change a filter, and review the selection. Focus remains usable and the queued files match the selected IDs. |
| Connect Lidarr and import a new artist | Test the URL and key, select the root, confirm the artist on the transfer, and watch the import finish. If the same artist is already in Lidarr, the action proceeds with its existing library path. |
| Diagnose a stuck job | Open a waiting or failed transfer at 360 px viewport width. Identify whether the peer is holding it, the app is retrying, or the destination needs attention. Take the action available for that state. |
| Recover from a disconnect | Interrupt the SSE stream during a transfer. After reconnecting, verify that the displayed job state agrees with the daemon and the user’s current route remains in place. |
