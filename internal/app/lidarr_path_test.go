package app

import (
	"fmt"
	"strings"
	"testing"

	"soulseekarr/internal/engine"
)

func TestMatchLidarrPathAcceptsMessyPeerFolders(t *testing.T) {
	query := LidarrQuery{Artist: "Children of Bodom", Album: "Hexed", Year: 2019}
	cases := []string{
		`Music\Children of Bodom\Hexed`,
		`Music/Children of Bodom/2019 Hexed`,
		`Music/Children of Bodom/[2019] Hexed`,
		`Music/Children of Bodom/Hexed - 2019`,
		`Music/Children of Bodom/Hexed (2019)`,
		`Music/Children of Bodom/Hexed [2019] FLAC`,
		`Downloads/Children of Bodom - Hexed (2019)`,
		`@@share/Music/Children Of Bodom/Albums/2019 Hexed`,
		`Music/Children of Bodom/Hexed [2019] [FLAC 24-bit 96kHz]`,
		`Music/Children of Bodom/Hexed [2019 FLAC]`,
		`Music/Children of Bodom/Hexed (Deluxe Edition)`,
		`Music/childrenofbodom/Children of Bodom/Hexed (Deluxe Version) (Album)`,
		`Music/Children of Bodom/Hexed - 2019 Remaster`,
		`Music/Children of Bodom/Hexed/FLAC`,
		`Downloads/Children of Bodom - 2019 - Hexed`,
		`Downloads/2019 – Children of Bodom — Hexed`,
		`Downloads/Children of Bodom-Hexed`,
		`Music/Children of Bodom/Studio Albums/2019/Hexed`,
		`Music/Children of Bodom - Discography/Hexed`,
	}
	for _, folder := range cases {
		match, ok := matchLidarrPath(query, folder)
		if !ok {
			t.Fatalf("rejected %q", folder)
		}
		if !lidarrSameName(match.Artist, query.Artist) || !lidarrSameName(match.Album, query.Album) {
			t.Fatalf("%q => %+v", folder, match)
		}
	}
}

func TestMatchLidarrPathRejectsOtherAlbums(t *testing.T) {
	query := LidarrQuery{Artist: "Children of Bodom", Album: "Hexed"}
	for _, folder := range []string{
		`Music/Children of Bodom/Halo of Blood`,
		`Music/Wintersun/Hexed`,
		`Music/Children of Bodom/Time II`,
		`Music/Children of Bodom/Hexed II`,
		`Music/Children of Bodom/Hexed (Live)`,
		`Music/Children of Bodom/Wintersun/Hexed`,
	} {
		if match, ok := matchLidarrPath(query, folder); ok {
			t.Fatalf("accepted %q as %+v", folder, match)
		}
	}
}

func TestMatchLidarrPathAcceptsNumberedAlbumLabels(t *testing.T) {
	for _, folder := range []string{
		`K-Pop/aespa - LEMONADE - The 2nd Album`,
		`Musique/[2026] aespa - LEMONADE - The 2nd Album`,
		`Music/Korean/aespa/aespa - LEMONADE - The 2nd Album - Album (2026) (320)`,
		`Music/aespa - Discography/[2026.05.29] - aespa - Lemonade (Second Korean Studio Album) (Hi-Res FLAC 24:96)`,
	} {
		match, ok := matchLidarrPath(LidarrQuery{Artist: "aespa", Album: "LEMONADE"}, folder)
		if !ok || match.Artist != "aespa" || match.Album != "LEMONADE" {
			t.Fatalf("%q => %+v ok=%v", folder, match, ok)
		}
	}
	for _, folder := range []string{
		`Music/aespa/aespa - LEMONADE (Zedd Remix)`,
		`Music/aespa/aespa - LEMONADE II - The 2nd Album`,
	} {
		if match, ok := matchLidarrPath(LidarrQuery{Artist: "aespa", Album: "LEMONADE"}, folder); ok {
			t.Fatalf("accepted %q as %+v", folder, match)
		}
	}
}

func TestMatchLidarrPathKeepsYearOnlyAlbumTitle(t *testing.T) {
	match, ok := matchLidarrPath(LidarrQuery{Artist: "Prince", Album: "1984"}, `Music/Prince/1984`)
	if !ok || !lidarrSameName(match.Album, "1984") {
		t.Fatalf("year album: %+v ok=%v", match, ok)
	}
}

func TestMatchLidarrPathTextQuery(t *testing.T) {
	match, ok := matchLidarrPath(LidarrQuery{Text: "children of bodom hexed"}, `Music/Children of Bodom/Hexed - 2019`)
	if !ok || !lidarrSameName(match.Album, "Hexed") {
		t.Fatalf("text query: %+v ok=%v", match, ok)
	}
}

func TestMatchLidarrPathPreservesRequestedNamesAndYear(t *testing.T) {
	cases := []struct {
		artist, album, folder string
		year                  int
	}{
		{"Artist", "Rise - Fall", `Music/Artist/Rise - Fall`, 0},
		{"Artist - Name", "Rise - Fall", `Music/Artist - Name - Rise - Fall [2020] FLAC`, 2020},
		{"Artist", "Before 2000", `Music/Artist/Before 2000 [2021] FLAC`, 2021},
		{"Artist", "1989", `Music/Artist/1989 - 2014 [FLAC]`, 2014},
		{"Artist", "1989", `Music/Artist/2014 - 1989 [FLAC]`, 2014},
		{"Artist", "Album (Deluxe Edition)", `Music/Artist/Album (Deluxe Edition) [2019]`, 2019},
		{"AC/DC", "Back in Black", `Music/AC-DC/BACK_IN_BLACK [1980] FLAC`, 1980},
	}
	for _, tc := range cases {
		t.Run(tc.folder, func(t *testing.T) {
			match, ok := matchLidarrPath(LidarrQuery{Artist: tc.artist, Album: tc.album}, tc.folder)
			if !ok || match.Artist != tc.artist || match.Album != tc.album || match.Year != tc.year {
				t.Fatalf("match=%+v ok=%v, want %q - %q (%d)", match, ok, tc.artist, tc.album, tc.year)
			}
		})
	}
}

func TestMatchLidarrPathTextKeepsArtistWithYear(t *testing.T) {
	for _, folder := range []string{`Music/The 1975/Notes on a Conditional Form`, `Music/The 1975 - Notes on a Conditional Form`} {
		match, ok := matchLidarrPath(LidarrQuery{Text: "the 1975 notes on a conditional form"}, folder)
		if !ok || match.Artist != "The 1975" || match.Album != "Notes on a Conditional Form" {
			t.Fatalf("%q => %+v ok=%v", folder, match, ok)
		}
	}
	for _, folder := range []string{`Music/The 1975/Notes`, `Music/The 1975 - Notes`} {
		if match, ok := matchLidarrPath(LidarrQuery{Artist: "The", Album: "Notes"}, folder); ok {
			t.Fatalf("matched a different artist in %q: %+v", folder, match)
		}
	}
}

func TestLidarrFoldersKeepMessyAlbumDirectories(t *testing.T) {
	hits := []Result{
		{Peer: "peer-a", Folder: `Music\Children of Bodom\2019 Hexed`},
		{Peer: "peer-a", Folder: `Music/Children of Bodom/2019 Hexed`},
		{Peer: "peer-b", Folder: `Music/Children of Bodom/Hexed - 2019`},
		{Peer: "peer-c", Folder: `Music/Children of Bodom/Halo of Blood`},
	}
	folders, peers := lidarrFolders(LidarrQuery{Artist: "Children of Bodom", Album: "Hexed"}, hits)
	if len(folders) != 2 || len(peers) != 2 {
		t.Fatalf("folders=%d peers=%d", len(folders), len(peers))
	}
	for _, folder := range folders {
		if !lidarrSameName(folder.album.Title, "Hexed") || folder.album.Year != 2019 || strings.Contains(folder.dir, `\`) {
			t.Fatalf("unexpected folder: %+v", folder)
		}
	}
}

func TestLidarrFoldersPrioritizeCompleteSearchResults(t *testing.T) {
	const folder = `Music/Children of Bodom/2019 Hexed`
	var hits []Result
	for i := range lidarrPeerLimit + 1 {
		count := 11
		if i == lidarrPeerLimit {
			count = 14
		}
		for n := range count {
			hits = append(hits, Result{Peer: fmt.Sprintf("peer-%d", i), Folder: folder, Name: fmt.Sprintf("%02d.mp3", n+1)})
		}
	}
	folders, peers := lidarrFolders(LidarrQuery{Artist: "Children of Bodom", Album: "Hexed"}, hits)
	if len(peers) != lidarrPeerLimit || len(folders) != lidarrPeerLimit {
		t.Fatalf("folders=%d peers=%d", len(folders), len(peers))
	}
	if folders[0].hitCount != 14 || folders[0].peer != fmt.Sprintf("peer-%d", lidarrPeerLimit) || peers[0].peer != folders[0].peer {
		t.Fatalf("complete search result was skipped or ranked too low: %+v", folders)
	}
}

func TestLidarrSnapshotMatchesHexedFourteenTrackEdition(t *testing.T) {
	titles := []string{
		"This Road", "Under Grass and Clover", "Glass Houses", "Hecate’s Nightmare",
		"Kick in a Spleen", "Platitudes and Barren Words", "Hexed", "Relapse (The Nature of My Crime)",
		"Say Never Look Back", "Soon Departed", "Knuckleduster", "I Worship Chaos (live)",
		"Morrigan (live)", "Knuckleduster (remix)",
	}
	const dir = `@@share/Music/Children Of Bodom/2019 Hexed`
	var listing []engine.File
	var expected []LidarrTrack
	filenameSpelling := strings.NewReplacer("’", "'", "(live)", "(Live)", "(remix)", "(Remix)")
	for i, title := range titles {
		expected = append(expected, LidarrTrack{Disc: 1, Number: i + 1, Title: title})
		name := filenameSpelling.Replace(title)
		listing = append(listing, engine.File{Path: fmt.Sprintf(`%s\%02d - %s.mp3`, strings.ReplaceAll(dir, "/", `\`), i+1, name), Size: 16})
	}
	folders, _ := lidarrFolders(LidarrQuery{Artist: "Children of Bodom", Album: "Hexed"}, []Result{{Peer: "fixture", Folder: dir}})
	if len(folders) != 1 {
		t.Fatalf("album folder did not match: %v", folders)
	}
	snapshot, ok := folders[0].snapshot(listing, expected)
	if !ok || len(snapshot.Files) != 14 || snapshot.Album != "Hexed" {
		t.Fatalf("complete album was rejected: ok=%v files=%d", ok, len(snapshot.Files))
	}
	if _, ok := folders[0].snapshot(listing[:11], expected); ok {
		t.Fatal("accepted the 11-track edition when 14 tracks were expected")
	}
}

func TestLidarrSnapshotMatchesArtistAlbumTrackPrefixes(t *testing.T) {
	folder := lidarrFolder{
		peer:  "fixture",
		dir:   "Music/Juniper Static/Night Atlas",
		album: LidarrAlbum{Artist: "Juniper Static", Title: "Night Atlas"},
	}
	expected := []LidarrTrack{
		{Disc: 1, Number: 1, Title: "Voice Memo (Winter version)"},
		{Disc: 1, Number: 2, Title: "First Light"},
		{Disc: 1, Number: 3, Title: "First Light"},
	}
	for _, separator := range []string{" - ", "_"} {
		t.Run(separator, func(t *testing.T) {
			var listing []engine.File
			for _, track := range expected {
				name := strings.Join([]string{folder.album.Artist, folder.album.Title, fmt.Sprintf("%02d", track.Number), track.Title}, separator)
				listing = append(listing, engine.File{Path: folder.dir + "/" + name + ".flac", Size: 16})
			}
			if snapshot, ok := folder.snapshot(listing, expected); !ok || len(snapshot.Files) != len(expected) {
				t.Fatalf("complete catalog-matching album was rejected: %+v", listing)
			}
			listing[0].Path = strings.ReplaceAll(listing[0].Path, "Winter", "Summer")
			if _, ok := folder.snapshot(listing, expected); ok {
				t.Fatal("accepted a different edition")
			}
		})
	}
}
