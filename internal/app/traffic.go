package app

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
	_ "time/tzdata"

	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

type WeeklySchedule struct {
	Enabled  bool   `json:"enabled"`
	TimeZone string `json:"time_zone"`
	Hours    []int  `json:"hours"`
	zone     *time.Location
}

func (w *WeeklySchedule) validate() error {
	if w.TimeZone == "" || len(w.TimeZone) > 64 {
		return errors.New("choose a valid time zone")
	}
	zone, err := time.LoadLocation(w.TimeZone)
	if err != nil {
		return errors.New("choose a valid time zone, such as America/Toronto or UTC")
	}
	if len(w.Hours) > 168 {
		return errors.New("a week has 168 hourly blocks")
	}
	w.Hours = append([]int{}, w.Hours...)
	slices.Sort(w.Hours)
	for i, hour := range w.Hours {
		if hour < 0 || hour >= 168 || (i > 0 && hour == w.Hours[i-1]) {
			return errors.New("schedule hours must be unique values between 0 and 167")
		}
	}
	w.zone = zone
	return nil
}

func (w WeeklySchedule) allows(now time.Time) bool {
	if !w.Enabled {
		return true
	}
	local := now.In(w.zone)
	day := (int(local.Weekday()) + 6) % 7
	_, allowed := slices.BinarySearch(w.Hours, day*24+local.Hour())
	return allowed
}

type TrafficSettings struct {
	Limits   config.TransferLimits `json:"limits"`
	Schedule WeeklySchedule        `json:"schedule"`
}

type TransferWindow struct {
	Allowed   bool   `json:"allowed"`
	Scheduled bool   `json:"scheduled"`
	TimeZone  string `json:"time_zone"`
}

func (s *Service) loadTraffic() error {
	s.traffic = TrafficSettings{Limits: s.Config.Transfers.TransferLimits, Schedule: WeeklySchedule{TimeZone: "Local"}}
	if err := s.GetSetting("traffic", &s.traffic); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := s.traffic.Limits.Validate(); err != nil {
		return err
	}
	return s.traffic.Schedule.validate()
}

func (s *Service) TrafficSettings() TrafficSettings {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	v := s.traffic
	v.Schedule.Hours = slices.Clone(v.Schedule.Hours)
	return v
}

func (s *Service) TransferWindow() TransferWindow {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	return TransferWindow{Allowed: s.transfersAllowed, Scheduled: s.traffic.Schedule.Enabled, TimeZone: s.traffic.Schedule.TimeZone}
}

func (s *Service) SetTrafficSettings(v TrafficSettings) error {
	if err := v.Limits.Validate(); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if err := v.Schedule.validate(); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	if err := s.SetSetting("traffic", v); err != nil {
		return err
	}
	s.traffic = v
	s.applyTransferWindow(time.Now(), true)
	s.signal()
	return nil
}

// applyTransferWindow runs with transferMu held, or before the workers start.
func (s *Service) applyTransferWindow(now time.Time, settingsChanged bool) {
	allowed := s.traffic.Schedule.allows(now)
	if allowed == s.transfersAllowed && !settingsChanged {
		return
	}
	s.transfersAllowed = allowed
	if !allowed {
		for _, stop := range s.running {
			stop()
		}
	}
	l := s.traffic.Limits
	s.downloadRate.SetKiBPerSecond(l.MaxDownloadKiB)
	if s.Network != nil {
		s.Network.SetTransferPolicy(engine.TransferPolicy{
			Allowed: allowed, MaxConnections: l.MaxConnections, UploadSlots: l.UploadSlots, MaxUploadKiB: l.MaxUploadKiB,
		})
	}
	s.Events.Publish("transfer.policy_changed", "", nil)
}
