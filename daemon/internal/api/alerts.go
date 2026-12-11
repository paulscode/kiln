package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/notify"
)

type alertState struct {
	mu       sync.Mutex
	lastJSON string
	notified map[string]time.Time
}

// computeAlerts derives the conditions worth the owner's attention from current state.
func (s *Server) computeAlerts() []model.Alert {
	alerts := []model.Alert{}
	eng := s.Engine.Status()
	switch eng.State {
	case model.EngineError:
		alerts = append(alerts, model.Alert{ID: "engine-error", Level: "error", Title: "The build engine is not running",
			Message: eng.Message, Href: "/activity"})
	case model.EnginePaused:
		if eng.PauseReason == model.PauseManual {
			msg := "New builds are refused until you resume."
			if eng.Frozen {
				msg = "Running builds are frozen and new ones are refused until you resume."
			}
			alerts = append(alerts, model.Alert{ID: "paused", Level: "info", Title: "Builds are paused", Message: msg, Href: "/"})
		}
	}
	if s.Storage.GuardTripped() {
		disk := s.Storage.Disk()
		alerts = append(alerts, model.Alert{ID: "disk-guard", Level: "error", Title: "Disk guard is holding builds",
			Message: fmt.Sprintf("Only %s is free on the server's disk. Free some space or prune the cache; builds resume on their own.", human(disk.FreeBytes)),
			Href:    "/storage"})
	}
	if eng.NetworkFallbackReason != "" {
		alerts = append(alerts, model.Alert{ID: "network-fallback", Level: "warn", Title: "Build network isolation is not active",
			Message: eng.NetworkFallbackReason, Href: "/settings"})
	}
	if emu := s.Engine.Emulated(); len(emu) > 0 && eng.State != model.EngineError {
		alerts = append(alerts, model.Alert{ID: "emulation", Level: "warn", Title: "This node also offers emulated platforms",
			Message: "The host's emulators could not be hidden from the build engine, so builds for " + strings.Join(emu, ", ") +
				" would run under emulation here instead of failing. Give each node an explicit --platform when you add it to a builder.",
			Href: "/clients"})
	}
	if ok, why := s.Governor.Available(); !ok {
		alerts = append(alerts, model.Alert{ID: "limits-unavailable", Level: "warn", Title: "Resource limits are not available",
			Message: "Builds run without CPU or memory caps on this system: " + why + ".", Href: "/settings"})
	}
	list := s.Clients.List()
	usable := 0
	now := time.Now()
	for _, c := range list {
		if c.Status == model.ClientActive || c.Status == model.ClientPending {
			usable++
		}
		if c.ExpiresAt == nil {
			continue
		}
		switch {
		case c.Status == model.ClientExpired:
			alerts = append(alerts, model.Alert{ID: "cert-expired:" + c.ID, Level: "warn", Title: "A client certificate has expired",
				Message: fmt.Sprintf("%s can no longer connect. Renew it from the Clients page.", c.Name), Href: "/clients"})
		case c.Status == model.ClientActive && c.ExpiresAt.Sub(now) < 30*24*time.Hour:
			days := int(c.ExpiresAt.Sub(now).Hours()/24) + 1
			alerts = append(alerts, model.Alert{ID: "cert-expiring:" + c.ID, Level: "warn", Title: "A client certificate expires soon",
				Message: fmt.Sprintf("%s's certificate expires in %d day(s). Renew it from the Clients page.", c.Name, days), Href: "/clients"})
		}
	}
	if len(s.Book.Endpoints()) == 0 {
		alerts = append(alerts, model.Alert{ID: "no-address", Level: "warn", Title: "The build port has no address",
			Message: "StartOS is not publishing the build port on any address, so workstations cannot connect. Enable an address for the Build Port interface in StartOS.", Href: "/clients"})
	}
	if usable == 0 {
		alerts = append(alerts, model.Alert{ID: "no-clients", Level: "info", Title: "Connect your first workstation",
			Message: "Add a client to get the one-line command that points docker buildx at this node.", Href: "/clients"})
	}
	if ca := s.CA.Info(); ca.ExpiresAt.Sub(now) < 90*24*time.Hour {
		alerts = append(alerts, model.Alert{ID: "ca-expiring", Level: "warn", Title: "The certificate authority expires soon",
			Message: "Reset the certificate authority from Settings and enroll your workstations again.", Href: "/settings"})
	}
	return alerts
}

func human(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// watchAlerts republishes the alert list whenever it changes, and sends the notifications
// that hang off alerts (certificate expiry, guards).
func (s *Server) watchAlerts(stop <-chan struct{}) {
	s.alerts.notified = map[string]time.Time{}
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	check := func() {
		alerts := s.computeAlerts()
		data, _ := json.Marshal(alerts)
		s.alerts.mu.Lock()
		changed := string(data) != s.alerts.lastJSON
		s.alerts.lastJSON = string(data)
		var send []model.Alert
		for _, a := range alerts {
			event := ""
			switch {
			case len(a.ID) > 5 && a.ID[:5] == "cert-":
				event = "cert.expiring"
			case a.ID == "disk-guard":
				event = "guard"
			}
			if event == "" {
				continue
			}
			if last, ok := s.alerts.notified[a.ID]; ok && time.Since(last) < 24*time.Hour {
				continue
			}
			s.alerts.notified[a.ID] = time.Now()
			send = append(send, a)
		}
		s.alerts.mu.Unlock()
		if changed {
			s.Hub.Publish("alerts", alerts)
		}
		for _, a := range send {
			event := "cert.expiring"
			if a.ID == "disk-guard" {
				event = "guard"
			}
			s.Notifier.Send(notify.Message{Event: event, Level: a.Level, Title: a.Title, Body: a.Message})
		}
	}
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			check()
		}
	}
}
