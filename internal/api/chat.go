package api

import "net/http"

func (s *Server) listChat(w http.ResponseWriter, r *http.Request) {
	v, err := s.app.Conversations()
	respond(w, r, 200, v, err)
}

func (s *Server) getChat(w http.ResponseWriter, r *http.Request) {
	v, err := s.app.ChatHistory(r.URL.Query().Get("peer"))
	respond(w, r, 200, v, err)
}

func (s *Server) sendChat(w http.ResponseWriter, r *http.Request) {
	var in struct{ Peer, Text string }
	if !read(w, r, &in) {
		return
	}
	if err := s.app.SendChat(in.Peer, in.Text); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) readChat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Peer    string `json:"peer"`
		Through int64  `json:"through"`
	}
	if !read(w, r, &in) {
		return
	}
	if err := s.app.MarkChatRead(in.Peer, in.Through); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
