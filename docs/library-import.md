# Organizing the music library

**Find → Download → Import and rename → Share.** Finish transfers in the download folder. Import the finished files into a separate music library and share that library through Soulseek. The raw download folder works as an inbox for failed or ambiguous imports.

```text
library/
  Juniper Static/
    Night Atlas/
      01 - First Light.flac
      02 - Meridian.flac
    Night Atlas (Deluxe)/
      01 - First Light.flac
```

Use album artist folders, the selected release’s title, and zero-padded track numbers. Keep distinct editions in separate album directories, use `Various Artists` for compilations with that album artist, and include disc numbers in filenames for multidisc releases. Preserve the audio format.

## Let Lidarr organize the library

On Synology, the same music directory can be Lidarr’s library root and Soulseekarr’s share. For example, `/volume1/media/library` is writable by Lidarr and indexed read-only by Soulseekarr. Keep `/volume1/media/downloads/complete` as a separate inbox that Lidarr can access. Lidarr does the final move and rename in its managed root and registers the tracks in its library. [Lidarr root folders and import](https://wiki.servarr.com/lidarr/quick-start-guide)

### When the search starts in Lidarr

The Newznab indexer lets Lidarr find Soulseekarr releases. The paired SABnzbd-compatible endpoint accepts the grab, tracks the Soulseek transfer, and reports the completed folder. Lidarr then imports and renames the files. [Bridge setup](lidarr-integration.md#setup) · [Lidarr download and import flow](https://wiki.servarr.com/lidarr/quick-start-guide)

### When the search starts in Soulseekarr

Queue the selected album in Soulseekarr and let it finish in the same download inbox. Use Lidarr’s **Wanted → Manual Import** with that completed folder, or use **Import with Lidarr** from the completed transfer after configuring the optional connection. In both cases Lidarr places the organized album into the same shared library. This also gives Lidarr the chance to register the tracks against the right release. [Lidarr manual import](https://github.com/Servarr/Wiki/blob/master/lidarr/faq.md) · [Lidarr naming settings](https://github.com/Servarr/Wiki/blob/master/lidarr/settings.md)

For the optional API handoff, send the completed folder and validated artist or release information to Lidarr. Verify which files landed in its library before showing the import as finished. Keep the completed transfer available when Lidarr reports an actionable error. Soularr demonstrates the general handoff from a Soulseek client. [Soularr workflow](https://github.com/mrusse/soularr#readme)

### Artist setup before import

Connect the instance under [Settings → Integrations → Lidarr](ui-ux.md#connecting-lidarr-in-settings). Lidarr’s completed-download import uses its own artist, album, and release records. Check whether the album artist exists by MusicBrainz artist ID when available. For a name-only match, show the candidate and its release so the user can confirm the correct artist. [Lidarr import service](https://github.com/Lidarr/Lidarr/blob/develop/src/NzbDrone.Core/MediaFiles/TrackImport/Manual/ManualImportService.cs) · [Lidarr artist API](https://github.com/Lidarr/Lidarr/blob/develop/src/Lidarr.Api.V1/Artist/ArtistController.cs)

- **Artist already in Lidarr.** Use the existing artist record and its library path. Resolve the album and release there, and show the destination before import.
- **Artist missing.** Offer **Add artist and import** with the matched identity, chosen library root, and Lidarr’s quality and metadata profiles. Default to monitoring **None** and leave **Search for missing albums** off, so the action is scoped to the current download. Show **Waiting for Lidarr to load the artist’s albums** if the release data is still pending. [Lidarr artist setup](https://wiki.servarr.com/lidarr/quick-start-guide)
- **Match unresolved.** Keep the download ready in the inbox and show the selection or metadata error. Let the user select a match or retry.

Keep artist creation and file import as distinct steps in the import job. Save the remote artist ID after creation. If the request times out or the daemon restarts, recheck Lidarr by MusicBrainz artist ID before retrying. Verify that the intended album and release are available before handing over the files. Test both existing and new artist imports against the pinned Lidarr version, including delayed metadata and a lost response after artist creation.

## Organize in Soulseekarr without Lidarr

1. **Read tags first.** Inspect finished audio files for album artist, album, title, track and disc numbers, and MusicBrainz IDs. Use file and folder names as supporting clues. A selected album from Search can supply context for matching.
2. **Look up the release when needed.** Use the MusicBrainz API to compare track titles, order, durations, and disc layout for candidate editions. Fetch and cache metadata per release. Send a descriptive user agent and honor MusicBrainz’s one-request-per-second limit. [MusicBrainz API](https://musicbrainz.org/doc/MusicBrainz_API)
3. **Review or auto-import.** Show the matched edition and proposed destination paths before moving files. Let the user enable automatic import for unambiguous matches. If two editions fit, tracks are missing from an intended album download, or a destination exists, show **Needs review** and keep the files in the download folder. An intentional single-track download can import into a known album without requiring its other tracks.
4. **Publish the organized files.** Move and rename files under an explicitly configured writable library root. The first built-in importer organizes paths and preserves existing tags. Tag writing can be a separate opt-in feature. Acoustic fingerprinting can help identify poorly tagged recordings in a later version, with release choice still based on album evidence. [Picard fingerprinting reference](https://picard-docs.musicbrainz.org/en/latest/tutorials/acoustid.html)

For music that is already shared, use Lidarr’s rename tools when it owns the library. A future built-in **Preview reorganization** action could reuse the import preview for an explicitly selected album. Routine share scans only index the paths they find.

## What it looks like in the app

| State | What the operator can see and do |
| --- | --- |
| **Ready to import** | The finished download shows **Import to library** with the destination and the configured organizer. |
| **Needs review** | A single panel shows the competing releases, unmatched tracks, or conflicting destinations. Choose the edition, inspect proposed paths, or leave the download in the inbox. |
| **Imported** | See the library path and, if sharing is enabled for that root, the share index status. A transfer can be complete while its library import is still pending. |
| **Indexed for sharing** | Show when the organized files appear in an enabled share index. Provide a link to the listed folder in Shares. |

Configure one organizer per library root. Either Lidarr manages it or Soulseekarr’s importer does. A configured share index can expose the library after import. Keep the incoming folder and incomplete files outside the share roots.

## Synology paths and recovery

- Put `downloads/` and `library/` under one host media directory when possible. The organizing container can mount the parent once at `/media`, making same-filesystem moves possible. With Lidarr managing the library, Soulseekarr can mount `/media/downloads` writable and `/media/library` read-only while using the same paths Lidarr sees. Keep SQLite state on its separate persistent mount. [Servarr Docker path guidance](https://wiki.servarr.com/docker-guide#consistent-and-well-planned-paths)
- Persist an import record and the approved destination for each file. Keep the source recoverable until publication is verified. For files on separate mounts, copy to a temporary file on the destination, verify the copy, publish it, then remove the original only for a confirmed move. Treat destination collisions as a review issue. A retry reconciles files already published before moving any remaining files.
- Refresh the share index after import so the organized names show up to peers. A failed match or move leaves the completed download available for review. Test a regular album, a deluxe edition, a multidisc album, filename collisions, and a restart partway through an import before enabling unattended moves.
