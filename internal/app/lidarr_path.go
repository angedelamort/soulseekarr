package app

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// lidarrPathMatch is the artist and album inferred from one peer folder.
type lidarrPathMatch struct {
	Artist string
	Album  string
	Year   int
}

const (
	lidarrPathSegmentLimit = 1024
	lidarrYearToken        = `(?:19|20)\d{2}`
	lidarrDateToken        = lidarrYearToken + `(?:[.\-]\d{2}[.\-]\d{2})?`
	lidarrYearTag          = `(?:\[` + lidarrDateToken + `\]|\(` + lidarrDateToken + `\))`
	lidarrFormatWord       = `(?:flac|mp3|lossless|hi[ -]?res|web|cd|cue|log|v[0-2]|320(?:[ -]?kbps)?|(?:16|24|32)(?:[ -]?bit)?|(?:44(?:\.1)?|48|88(?:\.2)?|96|176(?:\.4)?|192)(?:[ -]?khz)?)`
	lidarrFormatWords      = lidarrFormatWord + `(?:[ ,._+:\-]+` + lidarrFormatWord + `)*`
	lidarrEdition          = `(?:(?:deluxe|expanded|special|limited|anniversary)(?: edition| version)?|(?:` + lidarrYearToken + ` )?remaster(?:ed)?(?: ` + lidarrYearToken + `)?)`
	lidarrAlbumType        = `(?:(?:the )?(?:\d{1,2}(?:st|nd|rd|th)|first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth) (?:(?:korean|japanese|english) )?(?:(?:studio|mini|full[- ]length) )?album|album|ep)`
)

var (
	lidarrYearPrefix    = regexp.MustCompile(`^(?:` + lidarrYearToken + `[\s._–—-]+|` + lidarrYearTag + `[\s._–—-]*)`)
	lidarrYearSuffix    = regexp.MustCompile(`(?:[\s._–—-]+` + lidarrYearToken + `|[\s._–—-]*` + lidarrYearTag + `)$`)
	lidarrYearOnly      = regexp.MustCompile(`^(?:` + lidarrYearToken + `|` + lidarrYearTag + `)$`)
	lidarrYearValue     = regexp.MustCompile(lidarrYearToken)
	lidarrFormatTail    = regexp.MustCompile(`(?i)[\s._–—-]+(?:flac|mp3|lossless)(?:[ ._+\-]+` + lidarrFormatWord + `)*$`)
	lidarrFormatTag     = regexp.MustCompile(`(?i)^` + lidarrFormatWords + `$`)
	lidarrYearFormat    = regexp.MustCompile(`(?i)^` + lidarrYearToken + `[ ,._–—-]+` + lidarrFormatWords + `$`)
	lidarrFormatDir     = regexp.MustCompile(`(?i)^(?:flac|mp3|lossless|hi[ -]?res)(?:[ ._+\-]+` + lidarrFormatWord + `)*$`)
	lidarrEditionTag    = regexp.MustCompile(`(?i)^` + lidarrEdition + `$`)
	lidarrEditionTail   = regexp.MustCompile(`(?i)[\s_]+[-–—][\s_]+` + lidarrEdition + `$`)
	lidarrAlbumTypeTag  = regexp.MustCompile(`(?i)^` + lidarrAlbumType + `$`)
	lidarrAlbumTypeTail = regexp.MustCompile(`(?i)[\s_]+[-–—][\s_]+` + lidarrAlbumType + `$`)
	lidarrTagTail       = regexp.MustCompile(`[\s._–—-]*(?:\[([^\[\]]+)\]|\(([^()]+)\))$`)
	lidarrArtistSep     = regexp.MustCompile(`[\s_]+-[\s_]+|[–—]`)
	lidarrAnyDash       = regexp.MustCompile(`[-–—]`)
)

// matchLidarrPath identifies an album while the original remote folder remains
// available for browsing and downloading its files.
func matchLidarrPath(q LidarrQuery, folder string) (lidarrPathMatch, bool) {
	segments := lidarrPathSegments(folder)
	if len(segments) == 0 {
		return lidarrPathMatch{}, false
	}
	// A peer may put the audio in an additional format-specific directory.
	end := len(segments)
	for end > 1 && lidarrFormatDir.MatchString(segments[end-1]) && !lidarrSameName(segments[end-1], q.Album) {
		end--
	}
	if end < len(segments) {
		if match, ok := matchLidarrFolder(q, segments[:end]); ok {
			return match, true
		}
	}
	return matchLidarrFolder(q, segments)
}

func matchLidarrFolder(q LidarrQuery, segments []string) (lidarrPathMatch, bool) {
	leaf := segments[len(segments)-1]
	if len(leaf) > lidarrPathSegmentLimit {
		return lidarrPathMatch{}, false
	}
	artist := lidarrPathArtist(segments[:len(segments)-1], q.Artist)
	album, year := lidarrCleanName(leaf, q.Album)
	parentMatch, parentOK := lidarrPathCandidate(q, artist, album, year)
	if parentOK && q.Album != "" {
		return parentMatch, true
	}

	// Try every separator. An artist or album title can itself contain a dash.
	separators := lidarrArtistSep
	if q.Artist != "" && q.Album != "" {
		separators = lidarrAnyDash
	}
	for _, sep := range separators.FindAllStringIndex(leaf, -1) {
		left := lidarrCleanArtist(strings.TrimRight(leaf[:sep[0]], " _"), q.Artist)
		leftYear := 0
		if !lidarrSameName(left, q.Artist) {
			// A combined folder can start with the release year. Preserve it if
			// the requested artist name includes it.
			prefix := lidarrYearPrefix.FindString(left)
			if prefix != "" && (q.Artist != "" || strings.ContainsAny(prefix, "-–—[()]") || !strings.Contains(LidarrName(q.Text), LidarrName(left))) {
				left = lidarrCleanArtist(strings.TrimPrefix(left, prefix), q.Artist)
				leftYear, _ = strconv.Atoi(lidarrYearValue.FindString(prefix))
			}
		}
		right, rightYear := lidarrCleanName(strings.TrimLeft(leaf[sep[1]:], " _"), q.Album)
		if q.Artist == "" && (lidarrGenericFolder(left) || lidarrYearOnly.MatchString(left)) {
			continue
		}
		if rightYear == 0 {
			rightYear = leftYear
		}
		if match, ok := lidarrPathCandidate(q, left, right, rightYear); ok {
			return match, true
		}
	}
	return parentMatch, parentOK
}

func lidarrPathSegments(folder string) []string {
	folder = strings.ReplaceAll(folder, "\\", "/")
	parts := strings.Split(folder, "/")
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && part != "." {
			segments = append(segments, part)
		}
	}
	return segments
}

func lidarrPathArtist(parents []string, want string) string {
	for i := len(parents) - 1; i >= 0; i-- {
		if len(parents[i]) > lidarrPathSegmentLimit {
			return ""
		}
		name := lidarrCleanArtist(parents[i], want)
		if lidarrSameName(name, want) {
			return name
		}
		genericName, _ := lidarrCleanName(name, "")
		if lidarrGenericFolder(genericName) || lidarrYearOnly.MatchString(name) || lidarrFormatDir.MatchString(name) {
			continue
		}
		// Collection roots such as "Artist - Discography" still identify the
		// artist when the other half is a recognized directory label.
		for _, sep := range lidarrArtistSep.FindAllStringIndex(name, -1) {
			left, right := strings.TrimSpace(name[:sep[0]]), strings.TrimSpace(name[sep[1]:])
			if lidarrGenericFolder(right) && (want == "" || lidarrSameName(left, want)) {
				return left
			}
			if lidarrGenericFolder(left) && (want == "" || lidarrSameName(right, want)) {
				return right
			}
		}
		// A more distant artist cannot identify an unrelated artist's folder.
		if want == "" {
			return name
		}
		break
	}
	return ""
}

func lidarrPathCandidate(q LidarrQuery, artist, album string, year int) (lidarrPathMatch, bool) {
	artistName, albumName := LidarrName(artist), LidarrName(album)
	if artistName == "" || albumName == "" ||
		q.Artist != "" && artistName != LidarrName(q.Artist) ||
		q.Album != "" && albumName != LidarrName(q.Album) {
		return lidarrPathMatch{}, false
	}
	if q.Artist == "" && q.Album == "" {
		words := strings.FieldsFunc(strings.ToLower(q.Text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		haystack := artistName + " " + albumName
		if year != 0 {
			haystack += " " + strconv.Itoa(year)
		}
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				return lidarrPathMatch{}, false
			}
		}
	}
	// Use the matched query spelling for Lidarr's parser and catalog lookup.
	if q.Artist != "" {
		artist = q.Artist
	}
	if q.Album != "" {
		album = q.Album
	}
	if len(artist)+len(album) > 210 {
		return lidarrPathMatch{}, false
	}
	return lidarrPathMatch{Artist: artist, Album: album, Year: year}, true
}

// Strip one annotation at a time, preserving a requested name such as "1989"
// or "Before 2000" even when it has additional release annotations.
func lidarrCleanName(name, want string) (string, int) {
	name = strings.TrimSpace(name)
	year := 0
	for !lidarrSameName(name, want) {
		next := lidarrStripFormat(name)
		var yearTag string
		if tag := lidarrTagTail.FindStringSubmatch(name); next == name && tag != nil {
			value := strings.TrimSpace(tag[1] + tag[2])
			if lidarrEditionTag.MatchString(value) || lidarrAlbumTypeTag.MatchString(value) {
				next = strings.TrimSuffix(name, tag[0])
			} else if lidarrYearFormat.MatchString(value) {
				next, yearTag = strings.TrimSuffix(name, tag[0]), value
			}
		}
		if next == name {
			next = lidarrEditionTail.ReplaceAllString(name, "")
		}
		if next == name {
			next = lidarrAlbumTypeTail.ReplaceAllString(name, "")
		}
		if next == name {
			prefix, suffix := lidarrYearPrefix.FindString(name), lidarrYearSuffix.FindString(name)
			// Preserve a leading year when it belongs to the requested title.
			if suffix != "" && (prefix == "" || want != "" && strings.HasPrefix(LidarrName(name), LidarrName(want))) {
				next, yearTag = strings.TrimSuffix(name, suffix), suffix
			} else if prefix != "" {
				next, yearTag = strings.TrimPrefix(name, prefix), prefix
			}
		}
		next = strings.TrimSpace(next)
		if next == "" || next == name {
			break
		}
		if yearTag != "" && year == 0 {
			year, _ = strconv.Atoi(lidarrYearValue.FindString(yearTag))
		}
		name = next
	}
	return name, year
}

// Artist names can contain years (for example, The 1975). Only strip audio
// format annotations from an artist directory or the artist part of a leaf.
func lidarrCleanArtist(name, want string) string {
	name = strings.TrimSpace(name)
	for !lidarrSameName(name, want) {
		next := lidarrStripFormat(name)
		if next == "" || next == name {
			break
		}
		name = next
	}
	return name
}

func lidarrStripFormat(name string) string {
	if tag := lidarrTagTail.FindStringSubmatch(name); tag != nil && lidarrFormatTag.MatchString(strings.TrimSpace(tag[1]+tag[2])) {
		return strings.TrimSpace(strings.TrimSuffix(name, tag[0]))
	}
	return strings.TrimSpace(lidarrFormatTail.ReplaceAllString(name, ""))
}

func lidarrSameName(got, want string) bool {
	return LidarrName(got) != "" && LidarrName(got) == LidarrName(want)
}

func lidarrGenericFolder(name string) bool {
	switch LidarrName(name) {
	case "", "music", "audio", "flac", "mp3", "lossless", "albums", "album", "studioalbums", "livealbums", "compilations", "singles", "eps", "discography", "collection", "collections", "remasters", "reissues", "downloads", "download", "media", "share", "shares":
		return true
	default:
		return strings.HasPrefix(name, "@@")
	}
}
