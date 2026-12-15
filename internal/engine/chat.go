package engine

import (
	"time"

	"soulseekarr/internal/protocol"
)

const (
	messageUser  = 22
	messageAcked = 23
)

type ChatMessage struct {
	ID   uint32
	Time time.Time
	Peer string
	Text string
}

func (c *Client) SendChat(peer, text string) error {
	var b protocol.Encoder
	b.String(peer)
	b.String(text)
	return c.send(messageUser, b)
}

func (c *Client) receiveChat(s *wire, d *protocol.Decoder) {
	id, timestamp := d.U32(), d.U32()
	m := ChatMessage{ID: id, Time: time.Unix(int64(timestamp), 0).UTC(), Peer: d.String(), Text: d.String()}
	if d.Err != nil || c.hooks.Message == nil || c.hooks.Message(m) != nil {
		return
	}
	var ack protocol.Encoder
	ack.U32(id)
	_ = s.send(false, messageAcked, ack)
}
