package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"soulseekarr/internal/engine"
)

type SoulseekSettings struct {
	Username      string `json:"username"`
	PasswordSaved bool   `json:"password_saved"`
	State         string `json:"state"`
	Port          int    `json:"port,omitempty"`
}

type soulseekAccount struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type soulseekSession interface {
	Connect(username, password string) error
	Disconnect()
}

func (s *Service) soulseekFile() string {
	return filepath.Join(filepath.Dir(s.Config.Storage.Database), ".soulseek-connection.json")
}

func (s *Service) loadSoulseekAccount() error {
	s.soulseekUser = strings.TrimSpace(s.Config.Soulseek.Username)
	s.soulseekPass = s.Config.Soulseek.Password
	b, err := os.ReadFile(s.soulseekFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved soulseekAccount
	if json.Unmarshal(b, &saved) != nil {
		return errors.New("invalid saved Soulseek connection")
	}
	s.soulseekUser = strings.TrimSpace(saved.Username)
	s.soulseekPass = saved.Password
	s.soulseekSaved = true
	return nil
}

func (s *Service) SoulseekCredentials() (string, string) {
	s.soulseekMu.Lock()
	defer s.soulseekMu.Unlock()
	return s.soulseekUser, s.soulseekPass
}

func (s *Service) SoulseekSettings() SoulseekSettings {
	user, pass := s.SoulseekCredentials()
	status := engine.Status{State: "not_configured"}
	if s.Network != nil {
		status = s.Network.Status()
	}
	return SoulseekSettings{Username: user, PasswordSaved: pass != "", State: status.State, Port: status.Port}
}

func validSoulseekUsername(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if r > unicode.MaxASCII || unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func (s *Service) saveSoulseekAccount(account soulseekAccount) error {
	b, err := json.Marshal(account)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.soulseekFile())
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".soulseek-connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Chmod(f.Name(), 0600); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.soulseekFile()); err != nil {
		_ = os.Remove(s.soulseekFile())
		if err = os.Rename(f.Name(), s.soulseekFile()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ConnectSoulseek(username, password string) error {
	session, ok := s.Network.(soulseekSession)
	if !ok {
		return fmt.Errorf("%w: demo mode uses local samples. Start Soulseekarr without --demo to connect", ErrInvalid)
	}
	username = strings.TrimSpace(username)
	if !validSoulseekUsername(username) {
		return fmt.Errorf("%w: enter a Soulseek username of up to 64 characters", ErrInvalid)
	}
	s.soulseekMu.Lock()
	if password == "" {
		password = s.soulseekPass
	}
	s.soulseekMu.Unlock()
	if password == "" || len(password) > 4096 || strings.ContainsAny(password, "\r\n\x00") {
		return fmt.Errorf("%w: enter the Soulseek password", ErrInvalid)
	}
	if err := s.saveSoulseekAccount(soulseekAccount{Username: username, Password: password}); err != nil {
		return err
	}
	s.soulseekMu.Lock()
	s.soulseekUser, s.soulseekPass, s.soulseekSaved = username, password, true
	s.soulseekMu.Unlock()
	if err := session.Connect(username, password); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	s.waitSoulseek(12 * time.Second)
	return nil
}

func (s *Service) DisconnectSoulseek() error {
	session, ok := s.Network.(soulseekSession)
	if !ok {
		return fmt.Errorf("%w: demo mode uses local samples. Start Soulseekarr without --demo to connect", ErrInvalid)
	}
	if err := s.saveSoulseekAccount(soulseekAccount{}); err != nil {
		return err
	}
	s.soulseekMu.Lock()
	s.soulseekUser, s.soulseekPass, s.soulseekSaved = "", "", true
	s.soulseekMu.Unlock()
	session.Disconnect()
	return nil
}

func (s *Service) waitSoulseek(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	defer cancel()
	for {
		switch s.Network.Status().State {
		case "connecting":
		default:
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(40 * time.Millisecond):
		}
	}
}
