package api

import (
	"net/http"

	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
)

func (s *Server) getStorage(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, 200, s.app.StorageSettings())
}

func (s *Server) getTraffic(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, 200, s.app.TrafficSettings())
}

func (s *Server) setTraffic(w http.ResponseWriter, r *http.Request) {
	var in app.TrafficSettings
	if !read(w, r, &in) {
		return
	}
	if err := s.app.SetTrafficSettings(in); err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, 200, s.app.TrafficSettings())
}

func (s *Server) setDownloadFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder string `json:"download_folder"`
	}
	if !read(w, r, &in) {
		return
	}
	if err := s.app.SetDownloadFolder(in.Folder); err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, 200, s.app.StorageSettings())
}

func (s *Server) setShareFolders(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folders []config.Share `json:"share_folders"`
	}
	if !read(w, r, &in) {
		return
	}
	if in.Folders == nil {
		fail(w, r, app.ErrInvalid)
		return
	}
	if err := s.app.SetShareFolders(in.Folders); err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, 200, s.app.StorageSettings())
}

func (s *Server) listFilesystem(w http.ResponseWriter, r *http.Request) {
	listing, err := s.app.ListDirectories(r.URL.Query().Get("path"))
	respond(w, r, 200, listing, err)
}
