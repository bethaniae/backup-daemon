// Package notify wraps desktop notifications, keeping the wording used by
// the C# application.
package notify

import (
	"log/slog"
	"sync"

	"github.com/egoist/mygo"
)

// Notifier shows notifications when enabled.
type Notifier struct {
	mu         sync.RWMutex
	enabled    bool
	showWindow func()
	log        *slog.Logger
}

// New returns a notifier. showWindow may be nil.
func New(showWindow func(), log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{enabled: true, showWindow: showWindow, log: log}
}

// SetEnabled turns notifications on or off.
func (n *Notifier) SetEnabled(enabled bool) {
	n.mu.Lock()
	n.enabled = enabled
	n.mu.Unlock()
}

// Enabled reports whether notifications are on.
func (n *Notifier) Enabled() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.enabled
}

// SetShowWindow replaces the click handler.
func (n *Notifier) SetShowWindow(fn func()) {
	n.mu.Lock()
	n.showWindow = fn
	n.mu.Unlock()
}

// Show displays a notification. It is best effort: failures are logged and
// never interrupt backups.
func (n *Notifier) Show(title, body string, isError bool) {
	if !n.Enabled() {
		return
	}
	if !mygo.NotificationsSupported() {
		n.log.Debug("notifications are not supported on this system", "title", title)
		return
	}
	notif := mygo.NewNotification(mygo.NotificationOptions{
		Title: title,
		Body:  body,
	})
	n.mu.RLock()
	showWindow := n.showWindow
	n.mu.RUnlock()
	if showWindow != nil {
		notif.OnClick(showWindow)
	}
	if err := notif.Show(); err != nil {
		n.log.Warn("show notification", "title", title, "error", err)
	}
}
