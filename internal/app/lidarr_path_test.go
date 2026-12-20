package app

import (
	"strings"
	"testing"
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
