package api

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"soulseekarr/internal/app"
)

const sabIDPrefix = "SABnzbd_nzo_"

type sabQueueSlot struct {
	ID           string  `json:"nzo_id"`
	Category     string  `json:"cat"`
	Title        string  `json:"filename"`
	Status       string  `json:"status"`
	SizeMiB      float64 `json:"mb"`
	RemainingMiB float64 `json:"mbleft"`
}

type sabHistorySlot struct {
	ID       string `json:"nzo_id"`
	Category string `json:"category"`
	Title    string `json:"name"`
	Status   string `json:"status"`
	Bytes    int64  `json:"bytes"`
	Storage  string `json:"storage"`
	Error    string `json:"fail_message"`
}

func sabError(w http.ResponseWriter, status int, message string) {
	jsonOut(w, status, map[string]any{"status": false, "error": message})
}

func (b *lidarrBridge) sabnzbd(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg := b.current()
	if !cfg.Enabled {
		http.NotFound(w, r)
		return
	}
	params := r.URL.Query()
	if !equal(params.Get("apikey"), cfg.DownloadKey) {
		sabError(w, http.StatusUnauthorized, "API Key Incorrect")
		return
	}
	mode := params.Get("mode")
	if mode == "addfile" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			sabError(w, http.StatusMethodNotAllowed, "Use a multipart POST to submit an NZB")
			return
		}
		b.sabAddFile(w, r, params)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		sabError(w, http.StatusMethodNotAllowed, "Use GET for this SABnzbd operation")
		return
	}
	switch mode {
	case "version":
		jsonOut(w, http.StatusOK, map[string]string{"version": "4.5.0"})
	case "get_config":
		jsonOut(w, http.StatusOK, map[string]any{"config": map[string]any{
			"misc":       map[string]any{"complete_dir": b.app.DownloadFolder(), "history_retention_option": "all"},
			"categories": []map[string]string{{"name": app.LidarrCategory, "dir": app.LidarrDirectory}},
		}})
	case "fullstatus":
		jsonOut(w, http.StatusOK, map[string]any{"status": map[string]string{"completedir": b.app.DownloadFolder()}})
	case "queue", "history":
		if params.Get("name") == "" {
			b.sabList(w, mode, params)
		} else {
			b.sabAction(w, mode, params)
		}
	case "retry":
		b.sabAction(w, mode, params)
	default:
		sabError(w, http.StatusBadRequest, "Unsupported SABnzbd operation")
	}
}

func (b *lidarrBridge) sabAddFile(w http.ResponseWriter, r *http.Request, params url.Values) {
	if params.Get("cat") != app.LidarrCategory {
		sabError(w, http.StatusBadRequest, "Set the download-client category to "+app.LidarrCategory)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	reader, err := r.MultipartReader()
	if err != nil {
		sabError(w, http.StatusBadRequest, "Expected an NZB file in the multipart upload")
		return
	}
	var token string
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			sabError(w, http.StatusBadRequest, "Invalid or oversized NZB upload")
			return
		}
		if part.FormName() != "name" && part.FormName() != "nzbfile" {
			continue
		}
		if token != "" {
			sabError(w, http.StatusBadRequest, "Submit one Soulseekarr NZB at a time")
			return
		}
		token = lidarrNZBToken(part)
		if token == "" {
			sabError(w, http.StatusBadRequest, "This NZB was not issued by Soulseekarr")
			return
		}
	}
	if token == "" {
		sabError(w, http.StatusBadRequest, "Missing Soulseekarr NZB")
		return
	}
	job, err := b.app.QueueLidarr(r.Context(), token)
	if err != nil {
		sabJobError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"status": true, "nzo_ids": []string{sabIDPrefix + job.ID}})
}

func lidarrNZBToken(reader io.Reader) string {
	decoder := xml.NewDecoder(reader)
	var nzb lidarrNZB
	if err := decoder.Decode(&nzb); err != nil || nzb.XMLName.Space != nzbNS {
		return ""
	}
	for {
		next, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		whitespace, ok := next.(xml.CharData)
		if err != nil || !ok || strings.TrimSpace(string(whitespace)) != "" {
			return ""
		}
	}
	var token string
	for _, meta := range nzb.Meta {
		if meta.Type != "soulseekarr" {
			continue
		}
		if token != "" || !lidarrHexID(meta.Value) {
			return ""
		}
		token = meta.Value
	}
	return token
}

func sabJobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrMissing):
		sabError(w, http.StatusNotFound, "The Soulseek result or download is no longer available. Search for the album again.")
	case errors.Is(err, app.ErrConflict):
		sabError(w, http.StatusConflict, "The download is already queued or its state has changed.")
	case errors.Is(err, app.ErrLimit):
		sabError(w, http.StatusServiceUnavailable, "The Soulseekarr transfer queue is full.")
	default:
		sabError(w, http.StatusInternalServerError, "Could not update the Soulseekarr transfer.")
	}
}

func (b *lidarrBridge) sabAction(w http.ResponseWriter, mode string, params url.Values) {
	value := params.Get("value")
	id, ok := strings.CutPrefix(value, sabIDPrefix)
	if !ok || !lidarrHexID(id) {
		sabError(w, http.StatusBadRequest, "Invalid Soulseekarr download ID")
		return
	}
	action := params.Get("name")
	switch {
	case mode == "retry":
		action = "retry"
	case action == "delete", mode == "queue" && (action == "pause" || action == "resume"):
		// Lidarr sends del_files=1 for queue removal and can remove completed
		// files itself. The adapter cancels the job or removes its history entry.
	default:
		sabError(w, http.StatusBadRequest, "Unsupported SABnzbd job operation")
		return
	}
	if err := b.app.LidarrAction(id, action); err != nil {
		sabJobError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"status": true, "nzo_id": value, "nzo_ids": []string{value}})
}

func (b *lidarrBridge) sabList(w http.ResponseWriter, mode string, params url.Values) {
	start, startErr := pageValue(params, "start", 0, 0)
	limit, limitErr := pageValue(params, "limit", 0, 0)
	if startErr != nil || limitErr != nil {
		sabError(w, http.StatusBadRequest, "Invalid start or limit")
		return
	}
	var jobs []app.Job
	if category := params.Get("category"); category == "" || category == app.LidarrCategory {
		jobs = b.app.LidarrJobs()
	}
	root := b.app.DownloadFolder()
	if mode == "queue" {
		sort.Slice(jobs, func(i, j int) bool { return jobs[i].Created.Before(jobs[j].Created) })
		slots := make([]sabQueueSlot, 0)
		for _, job := range jobs {
			status := "Queued"
			switch job.Status {
			case "completed", "failed", "canceled":
				continue
			case "paused":
				status = "Paused"
			case "transferring", "verifying":
				status = "Downloading"
			}
			size, remaining := sabJobSize(job)
			slots = append(slots, sabQueueSlot{ID: sabIDPrefix + job.ID, Category: app.LidarrCategory, Title: job.Title, Status: status,
				SizeMiB: float64(size) / (1 << 20), RemainingMiB: float64(remaining) / (1 << 20)})
		}
		jsonOut(w, http.StatusOK, map[string]any{"queue": map[string]any{"slots": sabWindow(slots, start, limit),
			"default_root_folder": root, "noofslots": len(slots)}})
		return
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Updated.After(jobs[j].Updated) })
	slots := make([]sabHistorySlot, 0)
	for _, job := range jobs {
		slot := sabHistorySlot{ID: sabIDPrefix + job.ID, Category: app.LidarrCategory, Title: job.Title}
		switch job.Status {
		case "completed":
			slot.Status, slot.Storage = "Completed", filepath.Join(job.DownloadRoot, job.Directory)
		case "failed":
			slot.Status, slot.Error = "Failed", job.Error
		case "canceled":
			slot.Status, slot.Error = "Failed", "Canceled in Soulseekarr."
		default:
			continue
		}
		slot.Bytes, _ = sabJobSize(job)
		slots = append(slots, slot)
	}
	jsonOut(w, http.StatusOK, map[string]any{"history": map[string]any{"slots": sabWindow(slots, start, limit), "noofslots": len(slots)}})
}

func sabJobSize(job app.Job) (size, remaining int64) {
	for _, file := range job.Files {
		if file.Status == "ignored" {
			continue
		}
		size += file.Size
		remaining += max(0, file.Size-file.Bytes)
	}
	return size, remaining
}

func sabWindow[T any](items []T, start, limit int) []T {
	items = items[min(start, len(items)):]
	if limit > 0 && limit < len(items) {
		items = items[:limit]
	}
	return items
}
