package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"soulseekarr/internal/engine"
)

const (
	LidarrCategory     = "soulseekarr"
	LidarrDirectory    = "lidarr"
	lidarrReleaseTTL   = 24 * time.Hour
	lidarrReleaseLimit = 512
)

type LidarrQuery struct {
	Text, Artist, Album string
	Year                int
}

type LidarrAlbum struct {
	Artist, Title string
	Year          int
}

type LidarrTrack struct {
	Disc, Number int
	Title        string
}

type LidarrRelease struct {
	Token, GUID           string    `json:"-"`
	FirstSeen             time.Time `json:"-"`
	Artist, Album, Format string
	Size                  int64
}

func (r LidarrRelease) Title() string {
	// Lidarr blocklists Usenet releases by title and publish date. A source
	// reference lets it reject one peer's copy without rejecting its alternatives.
	return r.Artist + " - " + r.Album + " [" + strings.ToUpper(r.Format) + "] [SSK" + r.GUID[:min(12, len(r.GUID))] + "]"
}

type lidarrSnapshot struct {
	LidarrRelease
	Files []Result
}

// FindLidarrReleases uses search hits to locate peer folders, then snapshots the
// audio files from the peer's folder listing. A search hit alone can be one track.
func (s *Service) FindLidarrReleases(ctx context.Context, q LidarrQuery, lookupTracks func(context.Context, LidarrAlbum) []LidarrTrack) ([]LidarrRelease, error) {
	query := q.Text
	if q.Artist != "" || q.Album != "" {
		query = strings.TrimSpace(q.Artist + " " + q.Album)
		if q.Artist == q.Album {
			query = q.Artist
		}
	}
	if len(query) < 2 || len(query) > 300 || strings.ContainsAny(query, "\r\n\x00") || LidarrName(query) == "" {
		return nil, ErrInvalid
	}
	timeout := s.Config.LidarrBridge.SearchTimeout
	search, err := s.NewSearch(SearchRequest{Query: query, Timeout: int(timeout / time.Second)})
	if err != nil {
		return nil, err
	}
	defer func() {
		s.searchMu.Lock()
		defer s.searchMu.Unlock()
		if entry := s.searches[search.ID]; entry != nil {
			s.removeSearch(entry)
			s.Events.Publish("search.finished", entry.ID, nil)
		}
	}()
	deadline := time.NewTimer(time.Until(search.Deadline))
	defer deadline.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case <-deadline.C:
	}
	page, err := s.Results(search.ID, &Filters{Extensions: []string{"flac", "mp3"}}, "recommended", "", 250)
	if err != nil {
		return nil, err
	}
	if page.Search.Partial == "connection_lost" && len(page.Items) == 0 {
		return nil, engine.ErrOffline
	}
	folders, peers := lidarrFolders(q, page.Items)
	browseCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	var wg sync.WaitGroup
	trackLists := make(map[LidarrAlbum][]LidarrTrack)
	if lookupTracks != nil && len(folders) > 0 {
		wg.Go(func() {
			lookupCtx, cancel := context.WithTimeout(browseCtx, 4*time.Second)
			defer cancel()
			for _, folder := range folders {
				if lookupCtx.Err() != nil {
					break
				}
				if _, lookedUp := trackLists[folder.album]; !lookedUp {
					trackLists[folder.album] = lookupTracks(lookupCtx, folder.album)
				}
			}
		})
	}
	for peer, listing := range peers {
		wg.Go(func() {
			listing.files, listing.err = s.Network.Browse(browseCtx, peer)
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshots := make([]lidarrSnapshot, 0, len(folders))
	for _, folder := range folders {
		listing := peers[folder.peer]
		if listing.err == nil {
			if snapshot, ok := folder.snapshot(listing.files, trackLists[folder.album]); ok {
				snapshots = append(snapshots, snapshot)
			}
		}
	}
	return s.saveLidarrSnapshots(ctx, snapshots)
}

type lidarrFolder struct {
	peer, dir string
	album     LidarrAlbum
}

type lidarrListing struct {
	files []engine.File
	err   error
}

var lidarrFolderSuffix = regexp.MustCompile(`(?i)(?:[ ._-]+(?:flac|mp3|lossless)|\s*[\[(](?:19[0-9]{2}|20[0-9]{2}|flac|mp3|lossless)[\])])$`)
var lidarrFolderYear = regexp.MustCompile(`^(?:19[0-9]{2}|20[0-9]{2})\s*[-_.]\s*`)
var lidarrTrackNumber = regexp.MustCompile(`^([0-9]{1,3})[ ._-]`)

func lidarrFolders(q LidarrQuery, hits []Result) ([]lidarrFolder, map[string]*lidarrListing) {
	peers := make(map[string]*lidarrListing)
	var folders []lidarrFolder
	seen := make(map[string]bool)
	for _, hit := range hits {
		key := hit.Peer + "\x00" + hit.Folder
		if seen[key] || hit.Peer == "" || hit.Folder == "" {
			continue
		}
		seen[key] = true
		if peers[hit.Peer] == nil && len(peers) >= 4 {
			continue
		}
		artist, album, ok := lidarrFolderNames(q, hit.Folder)
		if !ok {
			continue
		}
		if peers[hit.Peer] == nil {
			peers[hit.Peer] = &lidarrListing{}
		}
		folders = append(folders, lidarrFolder{peer: hit.Peer, dir: hit.Folder, album: LidarrAlbum{Artist: artist, Title: album, Year: q.Year}})
		if len(folders) == 24 {
			break
		}
	}
	return folders, peers
}

func lidarrFolderNames(q LidarrQuery, folder string) (string, string, bool) {
	parent, title := path.Split(folder)
	for {
		trimmed := strings.TrimSpace(lidarrFolderSuffix.ReplaceAllString(title, ""))
		if trimmed == title {
			break
		}
		title = trimmed
	}
	artist, album := path.Base(strings.TrimSuffix(parent, "/")), title
	if withoutYear := lidarrFolderYear.ReplaceAllString(title, ""); withoutYear != title {
		album = withoutYear
	} else if left, right, found := strings.Cut(title, " - "); found &&
		(q.Artist == "" && q.Album == "" || LidarrName(left) == LidarrName(q.Artist) || (q.Artist == "" && LidarrName(right) == LidarrName(q.Album))) {
		artist, album = left, right
	}
	artistName, albumName := LidarrName(artist), LidarrName(album)
	if artistName == "" || albumName == "" || len(artist)+len(album) > 210 ||
		q.Artist != "" && artistName != LidarrName(q.Artist) || q.Album != "" && albumName != LidarrName(q.Album) {
		return "", "", false
	}
	if q.Artist == "" && q.Album == "" {
		words := strings.FieldsFunc(strings.ToLower(q.Text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		for _, word := range words {
			if !strings.Contains(artistName+" "+albumName, word) {
				return "", "", false
			}
		}
	}
	return artist, album, true
}

func LidarrName(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

func (f lidarrFolder) snapshot(listing []engine.File, expected []LidarrTrack) (lidarrSnapshot, bool) {
	release := LidarrRelease{Artist: f.album.Artist, Album: f.album.Title}
	var files []Result
	paths := make(map[string]bool)
	pathBytes := 0
	for _, file := range listing {
		if !utf8.ValidString(file.Path) || strings.ContainsRune(file.Path, 0) {
			continue
		}
		remote := strings.ReplaceAll(file.Path, "\\", "/")
		if !strings.HasPrefix(remote, f.dir+"/") {
			continue
		}
		result := newResult(f.peer, file)
		switch result.Format {
		case "flac", "mp3":
		case "aac", "aiff", "alac", "ape", "m4a", "ogg", "opus", "wav", "wma", "wv":
			return lidarrSnapshot{}, false
		default:
			continue
		}
		pathBytes += len(file.Path)
		if result.Folder != f.dir || file.Size <= 0 || file.Size > math.MaxInt64-release.Size || len(files) >= 100 || pathBytes > 32<<10 ||
			release.Format != "" && release.Format != result.Format || paths[remote] {
			return lidarrSnapshot{}, false
		}
		paths[remote] = true
		release.Format = result.Format
		release.Size += file.Size
		files = append(files, result)
	}
	if len(files) == 0 || !lidarrCompleteTracks(files, expected) {
		return lidarrSnapshot{}, false
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	hash := sha256.New()
	for _, file := range files {
		hash.Write([]byte(file.ID + ":" + strconv.FormatInt(file.Size, 10) + "\n"))
	}
	release.GUID = hex.EncodeToString(hash.Sum(nil)[:16])
	return lidarrSnapshot{LidarrRelease: release, Files: files}, true
}

func lidarrCompleteTracks(files []Result, expected []LidarrTrack) bool {
	if len(expected) == 0 {
		seen := make(map[int]bool)
		for _, file := range files {
			if match := lidarrTrackNumber.FindStringSubmatch(file.Name); match != nil {
				number, _ := strconv.Atoi(match[1])
				// Even the unnumbered files cannot fill a gap beyond the folder's file count.
				if number == 0 || number > len(files) || seen[number] {
					return false
				}
				seen[number] = true
			}
		}
		return true
	}
	if len(files) != len(expected) {
		return false
	}
	byNumber := make(map[int]string, len(expected))
	for _, track := range expected {
		if track.Disc > 1 {
			return false
		}
		byNumber[track.Number] = LidarrName(track.Title)
	}
	var unnumbered []string
	for _, file := range files {
		stem := strings.TrimSuffix(file.Name, path.Ext(file.Name))
		if match := lidarrTrackNumber.FindStringSubmatch(stem); match != nil {
			number, _ := strconv.Atoi(match[1])
			if title, ok := byNumber[number]; ok && title == LidarrName(stem[len(match[0]):]) {
				delete(byNumber, number)
				continue
			}
		}
		// A title can itself start with a number, as in "99 Problems".
		unnumbered = append(unnumbered, LidarrName(stem))
	}
	remaining := make(map[string]int)
	for _, title := range byNumber {
		remaining[title]++
	}
	for _, title := range unnumbered {
		if remaining[title] == 0 {
			return false
		}
		remaining[title]--
	}
	return true
}

func (s *Service) saveLidarrSnapshots(ctx context.Context, snapshots []lidarrSnapshot) ([]LidarrRelease, error) {
	if len(snapshots) == 0 {
		return nil, nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	releases := make([]LidarrRelease, 0, len(snapshots))
	for _, snapshot := range snapshots {
		var first sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT MIN(first_seen) FROM lidarr_releases WHERE guid=?", snapshot.GUID).Scan(&first); err != nil {
			return nil, err
		}
		if !first.Valid {
			first.Int64 = now.Unix()
		}
		data, err := json.Marshal(snapshot)
		if err != nil {
			return nil, err
		}
		snapshot.Token, snapshot.FirstSeen = ID(), time.Unix(first.Int64, 0).UTC()
		if _, err := tx.ExecContext(ctx, "INSERT INTO lidarr_releases(token,guid,first_seen,expires,data) VALUES(?,?,?,?,?)",
			snapshot.Token, snapshot.GUID, first.Int64, now.Add(lidarrReleaseTTL).UnixMilli(), data); err != nil {
			return nil, err
		}
		releases = append(releases, snapshot.LidarrRelease)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM lidarr_releases WHERE expires <= ? OR rowid IN
(SELECT rowid FROM lidarr_releases ORDER BY expires DESC, rowid DESC LIMIT -1 OFFSET ?)`, now.UnixMilli(), lidarrReleaseLimit); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return releases, nil
}

const lidarrReleaseColumns = "token,guid,first_seen,data"

func scanLidarrSnapshot(row interface{ Scan(...any) error }) (lidarrSnapshot, error) {
	var snapshot lidarrSnapshot
	var data []byte
	var firstSeen int64
	if err := row.Scan(&snapshot.Token, &snapshot.GUID, &firstSeen, &data); err != nil {
		return snapshot, err
	}
	snapshot.FirstSeen = time.Unix(firstSeen, 0).UTC()
	err := json.Unmarshal(data, &snapshot)
	return snapshot, err
}

func (s *Service) RecentLidarrReleases(ctx context.Context) ([]LidarrRelease, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lidarrReleaseColumns+` FROM lidarr_releases
WHERE rowid IN (SELECT MAX(rowid) FROM lidarr_releases WHERE expires > ? GROUP BY guid)
ORDER BY first_seen DESC, rowid DESC LIMIT 100`, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var releases []LidarrRelease
	for rows.Next() {
		snapshot, err := scanLidarrSnapshot(rows)
		if err != nil {
			return nil, err
		}
		releases = append(releases, snapshot.LidarrRelease)
	}
	return releases, rows.Err()
}

func (s *Service) lidarrSnapshot(ctx context.Context, token string) (lidarrSnapshot, error) {
	snapshot, err := scanLidarrSnapshot(s.DB.QueryRowContext(ctx, "SELECT "+lidarrReleaseColumns+" FROM lidarr_releases WHERE token=? AND expires > ?", token, time.Now().UnixMilli()))
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, ErrMissing
	}
	return snapshot, err
}

func (s *Service) LidarrRelease(ctx context.Context, token string) (LidarrRelease, error) {
	snapshot, err := s.lidarrSnapshot(ctx, token)
	return snapshot.LidarrRelease, err
}

func (s *Service) QueueLidarr(ctx context.Context, token string) (Job, error) {
	return s.queueSelection(LidarrDirectory, LidarrDirectory, "lidarr:"+token, token, func() (transferSelection, error) {
		snapshot, err := s.lidarrSnapshot(ctx, token)
		return transferSelection{files: snapshot.Files, title: snapshot.Title(), lidarr: true}, err
	})
}

func (s *Service) LidarrJobs() []Job {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	var jobs []Job
	for _, job := range s.jobs {
		if job.Lidarr && !job.LidarrHidden {
			jobs = append(jobs, cloneJob(job))
		}
	}
	return jobs
}

func (s *Service) LidarrAction(id, action string) error {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	job := s.jobs[id]
	if job == nil || !job.Lidarr {
		return ErrMissing
	}
	if action == "delete" {
		if job.LidarrHidden {
			return nil
		}
		switch job.Status {
		case "completed", "failed", "canceled":
			updated := cloneJob(job)
			updated.LidarrHidden = true
			if err := s.save(&updated); err != nil {
				return err
			}
			*job = updated
			return nil
		default:
			_, err := s.actionLocked(job, "cancel", true)
			return err
		}
	}
	if job.LidarrHidden {
		return ErrMissing
	}
	_, err := s.actionLocked(job, action, false)
	return err
}
