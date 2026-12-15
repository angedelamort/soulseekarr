package api

import (
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

const (
	newznabPath       = "/integrations/lidarr/newznab/api"
	sabnzbdPath       = "/integrations/lidarr/sabnzbd/api"
	nzbMIME           = "application/x-nzb"
	nzbNS             = "http://www.newzbin.com/DTD/2003/nzb"
	newznabNS         = "http://www.newznab.com/DTD/2010/feeds/attributes/"
	lidarrPageSize    = 25
	lidarrMaxPageSize = 100
)

type lidarrBridge struct {
	app      *app.Service
	config   config.LidarrBridge
	searchMu sync.Mutex
	searches map[app.LidarrQuery]*lidarrSearch
	active   int
}

type lidarrSearch struct {
	done     chan struct{}
	releases []app.LidarrRelease
	err      error
	expires  time.Time
}

func registerLidarrBridge(mux *http.ServeMux, a *app.Service) {
	if !a.Config.LidarrBridge.Enabled {
		mux.HandleFunc(newznabPath, http.NotFound)
		mux.HandleFunc(sabnzbdPath, http.NotFound)
		return
	}
	bridge := &lidarrBridge{app: a, config: a.Config.LidarrBridge, searches: make(map[app.LidarrQuery]*lidarrSearch)}
	mux.HandleFunc("GET "+newznabPath, bridge.newznab)
	mux.HandleFunc("GET "+sabnzbdPath, bridge.sabnzbd)
	mux.HandleFunc("POST "+sabnzbdPath, bridge.sabnzbd)
}

func (b *lidarrBridge) search(ctx context.Context, query app.LidarrQuery) ([]app.LidarrRelease, error) {
	key := app.LidarrQuery{Text: strings.ToLower(query.Text), Artist: strings.ToLower(query.Artist), Album: strings.ToLower(query.Album)}
	b.searchMu.Lock()
	now := time.Now()
	for key, search := range b.searches {
		if !search.expires.IsZero() && now.After(search.expires) {
			delete(b.searches, key)
		}
	}
	if search := b.searches[key]; search != nil {
		b.searchMu.Unlock()
		select {
		case <-search.done:
			return search.releases, search.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if b.active >= min(2, max(1, b.app.Config.Search.MaxActive-1)) || len(b.searches) >= 32 {
		b.searchMu.Unlock()
		return nil, app.ErrLimit
	}
	search := &lidarrSearch{done: make(chan struct{})}
	b.searches[key] = search
	b.active++
	b.searchMu.Unlock()

	// The short, bounded search is shared with any other requests for this query.
	searchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), b.config.SearchTimeout+10*time.Second)
	defer cancel()
	releases, err := b.app.FindLidarrReleases(searchCtx, query)
	b.searchMu.Lock()
	b.active--
	search.releases, search.err = releases, err
	search.expires = time.Now().Add(30 * time.Second)
	if err != nil {
		delete(b.searches, key)
	}
	close(search.done)
	b.searchMu.Unlock()
	return releases, err
}

const newznabCaps = `<caps>
  <server title="Soulseekarr"/>
  <limits max="100" default="25"/>
  <searching>
    <search available="yes" supportedParams="q" searchEngine="raw"/>
    <audio-search available="yes" supportedParams="q,artist,album" searchEngine="raw"/>
  </searching>
  <categories>
    <category id="3000" name="Audio">
      <subcat id="3010" name="MP3"/>
      <subcat id="3040" name="Lossless"/>
    </category>
  </categories>
</caps>`

type newznabFeed struct {
	XMLName     xml.Name      `xml:"rss"`
	Version     string        `xml:"version,attr"`
	Namespace   string        `xml:"xmlns:newznab,attr"`
	Title       string        `xml:"channel>title"`
	Link        string        `xml:"channel>link"`
	Description string        `xml:"channel>description"`
	Page        newznabPage   `xml:"channel>newznab:response"`
	Items       []newznabItem `xml:"channel>item"`
}

type newznabPage struct {
	Offset int `xml:"offset,attr"`
	Total  int `xml:"total,attr"`
}

type newznabItem struct {
	Title      string             `xml:"title"`
	GUID       newznabGUID        `xml:"guid"`
	Date       string             `xml:"pubDate"`
	Link       string             `xml:"link"`
	Enclosure  newznabEnclosure   `xml:"enclosure"`
	Attributes []newznabAttribute `xml:"newznab:attr"`
}

type newznabGUID struct {
	IsPermaLink bool   `xml:"isPermaLink,attr"`
	ID          string `xml:",chardata"`
}

type newznabEnclosure struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Length int64  `xml:"length,attr"`
}

type newznabAttribute struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type newznabError struct {
	XMLName     xml.Name `xml:"error"`
	Code        int      `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

func lidarrXML(w http.ResponseWriter, status int, contentType string, value any) {
	data, err := xml.Marshal(value)
	if err != nil {
		http.Error(w, "Could not encode the response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, xml.Header)
	_, _ = w.Write(data)
}

func (b *lidarrBridge) newznab(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	params := r.URL.Query()
	if !equal(params.Get("apikey"), b.config.IndexerKey) {
		lidarrXML(w, http.StatusUnauthorized, "application/xml", newznabError{Code: 100, Description: "Incorrect API key"})
		return
	}
	switch params.Get("t") {
	case "caps":
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, xml.Header+newznabCaps)
	case "get":
		b.downloadNZB(w, r, params.Get("id"))
	case "music", "search":
		b.newznabResults(w, r, params)
	default:
		lidarrXML(w, http.StatusBadRequest, "application/xml", newznabError{Code: 202, Description: "Unsupported Newznab operation"})
	}
}

func pageValue(params url.Values, name string, defaultValue, minValue int) (int, error) {
	if value := params.Get(name); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < minValue {
			return 0, app.ErrInvalid
		}
		return n, nil
	}
	return defaultValue, nil
}

func lidarrAudioCategory(format string) string {
	if format == "mp3" {
		return "3010"
	}
	return "3040"
}

func lidarrCategoryMatches(categories, category string) bool {
	if categories == "" {
		return true
	}
	for value := range strings.SplitSeq(categories, ",") {
		if value = strings.TrimSpace(value); value == "3000" || value == category {
			return true
		}
	}
	return false
}

func (b *lidarrBridge) newznabResults(w http.ResponseWriter, r *http.Request, params url.Values) {
	offset, offsetErr := pageValue(params, "offset", 0, 0)
	limit, limitErr := pageValue(params, "limit", lidarrPageSize, 1)
	if offsetErr != nil || limitErr != nil {
		lidarrXML(w, http.StatusBadRequest, "application/xml", newznabError{Code: 201, Description: "Invalid offset or limit"})
		return
	}
	categories := params.Get("cat")
	response := newznabFeed{Version: "2.0", Namespace: newznabNS, Title: "Soulseekarr", Link: b.config.BaseURL,
		Description: "Soulseek album search", Page: newznabPage{Offset: offset}}
	if !lidarrCategoryMatches(categories, "3010") && !lidarrCategoryMatches(categories, "3040") {
		lidarrXML(w, http.StatusOK, "application/rss+xml", response)
		return
	}
	query := app.LidarrQuery{Text: strings.Join(strings.Fields(params.Get("q")), " "),
		Artist: strings.TrimSpace(params.Get("artist")), Album: strings.TrimSpace(params.Get("album"))}
	var releases []app.LidarrRelease
	var err error
	if query == (app.LidarrQuery{}) {
		releases, err = b.app.RecentLidarrReleases(r.Context())
		matched := slices.ContainsFunc(releases, func(release app.LidarrRelease) bool {
			return lidarrCategoryMatches(categories, lidarrAudioCategory(release.Format))
		})
		if err == nil && !matched && offset == 0 && b.config.SetupArtist != "" {
			releases, err = b.search(r.Context(), app.LidarrQuery{Artist: b.config.SetupArtist, Album: b.config.SetupAlbum})
		}
	} else {
		releases, err = b.search(r.Context(), query)
	}
	if err != nil {
		status, response := http.StatusServiceUnavailable, newznabError{Code: 900, Description: "Soulseek search unavailable. Try again shortly."}
		if errors.Is(err, app.ErrInvalid) {
			status, response = http.StatusBadRequest, newznabError{Code: 201, Description: "Invalid music search"}
		} else if errors.Is(err, engine.ErrOffline) {
			response.Description = "Soulseek is offline. Try again after it reconnects."
		}
		lidarrXML(w, status, "application/xml", response)
		return
	}
	limit = min(limit, lidarrMaxPageSize)
	for _, release := range releases {
		category := lidarrAudioCategory(release.Format)
		if !lidarrCategoryMatches(categories, category) {
			continue
		}
		response.Page.Total++
		if response.Page.Total <= offset || len(response.Items) >= limit {
			continue
		}
		get := url.Values{"t": {"get"}, "id": {release.Token}, "apikey": {b.config.IndexerKey}}
		link := b.config.BaseURL + newznabPath + "?" + get.Encode()
		response.Items = append(response.Items, newznabItem{
			Title: release.Title(), GUID: newznabGUID{ID: "soulseekarr:" + release.GUID}, Date: release.FirstSeen.Format(time.RFC1123Z), Link: link,
			Enclosure:  newznabEnclosure{URL: link, Type: nzbMIME, Length: release.Size},
			Attributes: []newznabAttribute{{"category", "3000"}, {"category", category}, {"size", strconv.FormatInt(release.Size, 10)}, {"artist", release.Artist}, {"album", release.Album}},
		})
	}
	lidarrXML(w, http.StatusOK, "application/rss+xml", response)
}

type lidarrNZB struct {
	XMLName   xml.Name        `xml:"nzb"`
	Namespace string          `xml:"xmlns,attr,omitempty"`
	Meta      []lidarrNZBMeta `xml:"head>meta"`
	File      lidarrNZBFile   `xml:"file"`
}

type lidarrNZBMeta struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type lidarrNZBFile struct {
	Poster  string           `xml:"poster,attr"`
	Date    int64            `xml:"date,attr"`
	Subject string           `xml:"subject,attr"`
	Group   string           `xml:"groups>group"`
	Segment lidarrNZBSegment `xml:"segments>segment"`
}

type lidarrNZBSegment struct {
	Bytes  int    `xml:"bytes,attr"`
	Number int    `xml:"number,attr"`
	ID     string `xml:",chardata"`
}

func lidarrHexID(value string) bool {
	if len(value) != 32 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func (b *lidarrBridge) downloadNZB(w http.ResponseWriter, r *http.Request, token string) {
	if !lidarrHexID(token) {
		http.NotFound(w, r)
		return
	}
	release, err := b.app.LidarrRelease(r.Context(), token)
	if errors.Is(err, app.ErrMissing) {
		http.Error(w, "This result expired. Search for the album again.", http.StatusGone)
		return
	}
	if err != nil {
		http.Error(w, "Could not load the Soulseek release", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="soulseekarr.nzb"`)
	lidarrXML(w, http.StatusOK, nzbMIME, lidarrNZB{Namespace: nzbNS, Meta: []lidarrNZBMeta{{Type: "soulseekarr", Value: token}},
		File: lidarrNZBFile{Poster: "Soulseekarr <bridge@soulseekarr.invalid>", Date: release.FirstSeen.Unix(), Subject: release.Title(),
			Group: "soulseekarr.invalid", Segment: lidarrNZBSegment{Bytes: 1, Number: 1, ID: token + "@soulseekarr.invalid"}}})
}
