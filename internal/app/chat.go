package app

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"soulseekarr/internal/engine"
)

type ChatMessage struct {
	ID       int64  `json:"id"`
	Text     string `json:"text"`
	Time     string `json:"sent_at"`
	Outgoing bool   `json:"outgoing"`
	Unread   bool   `json:"unread"`
}

type Conversation struct {
	Peer   string `json:"peer"`
	Unread int    `json:"unread"`
}

func validChatPeer(peer string) bool {
	return strings.TrimSpace(peer) != "" && len(peer) <= 64 && utf8.ValidString(peer) && strings.IndexFunc(peer, unicode.IsControl) < 0
}

func (s *Service) Conversations() ([]Conversation, error) {
	rows, err := s.DB.Query("SELECT peer, SUM(unread) FROM chat_messages GROUP BY peer ORDER BY MAX(id) DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Conversation{}
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.Peer, &c.Unread); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) ChatHistory(peer string) ([]ChatMessage, error) {
	if !validChatPeer(peer) {
		return nil, ErrInvalid
	}
	rows, err := s.DB.Query("SELECT id,body,sent_at,outgoing,unread FROM chat_messages WHERE peer=? ORDER BY id DESC LIMIT 200", peer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.Text, &m.Time, &m.Outgoing, &m.Unread); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	slices.Reverse(out)
	return out, rows.Err()
}

func (s *Service) MarkChatRead(peer string, through int64) error {
	if !validChatPeer(peer) || through <= 0 {
		return ErrInvalid
	}
	res, err := s.DB.Exec("UPDATE chat_messages SET unread=0 WHERE peer=? AND id<=? AND unread=1", peer, through)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.Events.Publish("chat.updated", "", nil)
		}
	}
	return err
}

func (s *Service) SendChat(peer, text string) error {
	if !validChatPeer(peer) || strings.TrimSpace(text) == "" || len(text) > 2048 || strings.ContainsAny(text, "\r\n\x00") {
		return fmt.Errorf("%w: enter a username and a single-line message of up to 2048 bytes", ErrInvalid)
	}
	if err := s.Network.SendChat(peer, text); err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := s.storeChat(peer, text, now, true, nil); err != nil {
		return err
	}
	if s.Network.Status().State == "demo" {
		return s.storeChat(peer, "This is a simulated reply from the local demo.", now, false, nil)
	}
	return nil
}

func (s *Service) receiveChat(m engine.ChatMessage) error {
	if !validChatPeer(m.Peer) {
		return ErrInvalid
	}
	key := fmt.Sprintf("%d/%d/%s", m.ID, m.Time.Unix(), m.Peer)
	return s.storeChat(m.Peer, strings.ToValidUTF8(m.Text, "\uFFFD"), m.Time, false, key)
}

func (s *Service) storeChat(peer, text string, at time.Time, outgoing bool, key any) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert, err := tx.Exec(`INSERT INTO chat_messages(peer,body,sent_at,outgoing,unread,remote_key)
VALUES(?,?,?,?,?,?) ON CONFLICT(remote_key) DO NOTHING`, peer, text, at.Format(time.RFC3339), outgoing, !outgoing, key)
	if err != nil {
		return err
	}
	if n, _ := insert.RowsAffected(); n == 0 {
		return nil
	}
	if _, err = tx.Exec("DELETE FROM chat_messages WHERE id <= (SELECT id FROM chat_messages ORDER BY id DESC LIMIT 1 OFFSET 2000)"); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.Events.Publish("chat.updated", "", nil)
	return nil
}
