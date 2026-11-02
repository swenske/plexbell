// Package notify sends rendered announcements to notification services.
package notify

import "context"

// Action is a button of the notification that opens a URL.
type Action struct {
	Label string
	URL   string
}

// Message is a rendered notification.
type Message struct {
	Title     string
	Body      string
	Tags      []string
	Priority  int
	Click     string
	Actions   []Action
	Icon      string
	Image     []byte // poster, attached when not nil
	ImageType string // image/jpeg, image/png
}

// Notifier delivers messages.
type Notifier interface {
	Name() string
	Send(ctx context.Context, m Message) error
	// Check verifies the credentials without publishing anything visible when possible.
	Check(ctx context.Context) error
}
