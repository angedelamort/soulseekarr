package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"soulseekarr/internal/app"
)

// albumTracks uses Lidarr's own release-title parser to resolve the album in its
// library. An empty result means the bridge should use its folder checks alone.
func (l *lidarrState) albumTracks(ctx context.Context, connection lidarrConfig, candidate app.LidarrAlbum) []app.LidarrTrack {
	title := candidate.Artist + " - " + candidate.Title
	if candidate.Year > 0 {
		title += " (" + strconv.Itoa(candidate.Year) + ")"
	}
	title += " [FLAC]"
	var parsed struct {
		Artist struct{ ArtistName string }
		Albums []struct {
			ID       int
			Title    string
			Releases []struct {
				ID, TrackCount int
				Monitored      bool
			}
		}
	}
	if err := l.request(ctx, connection, http.MethodGet, "parse?"+url.Values{"title": {title}}.Encode(), nil, &parsed); err != nil ||
		len(parsed.Albums) != 1 || app.LidarrName(parsed.Artist.ArtistName) != app.LidarrName(candidate.Artist) {
		return nil
	}
	album := parsed.Albums[0]
	if album.ID <= 0 || app.LidarrName(album.Title) != app.LidarrName(candidate.Title) {
		return nil
	}
	releaseID, trackCount := 0, 0
	for _, release := range album.Releases {
		if release.Monitored {
			if releaseID != 0 || release.ID <= 0 {
				return nil
			}
			releaseID, trackCount = release.ID, release.TrackCount
		}
	}
	if releaseID == 0 {
		return nil
	}
	var tracks []struct {
		AlbumID, MediumNumber, AbsoluteTrackNumber int
		TrackNumber, Title                         string
	}
	if err := l.request(ctx, connection, http.MethodGet, "track?albumReleaseId="+strconv.Itoa(releaseID), nil, &tracks); err != nil ||
		len(tracks) == 0 || trackCount > 0 && len(tracks) != trackCount {
		return nil
	}
	expected := make([]app.LidarrTrack, 0, len(tracks))
	seen := make(map[[2]int]bool, len(tracks))
	for _, track := range tracks {
		number, err := strconv.Atoi(track.TrackNumber)
		if err != nil || number <= 0 {
			number = track.AbsoluteTrackNumber
		}
		disc := max(1, track.MediumNumber)
		position := [2]int{disc, number}
		if track.AlbumID != album.ID || number <= 0 || app.LidarrName(track.Title) == "" || seen[position] {
			return nil
		}
		seen[position] = true
		expected = append(expected, app.LidarrTrack{Disc: disc, Number: number, Title: track.Title})
	}
	return expected
}
