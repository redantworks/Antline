package domain

import "time"

type NotifyEvent string

const (
	NotifyNeedsHuman NotifyEvent = "needs_human"
	NotifyReady      NotifyEvent = "ready" // passed review, waits for a merge
	NotifyDone       NotifyEvent = "done"
	NotifyCLIUpdate  NotifyEvent = "cli_update"
)

// Notification is one entry of a user's bell.
type Notification struct {
	ID        uint        `json:"id" gorm:"primaryKey"`
	UserID    uint        `json:"-" gorm:"uniqueIndex:idx_notification_key;not null"`
	Key       string      `json:"-" gorm:"uniqueIndex:idx_notification_key;not null"` // reports a fact once
	Event     NotifyEvent `json:"event" gorm:"not null"`
	Title     string      `json:"title" gorm:"not null"`
	Message   string      `json:"message"`
	Link      string      `json:"link" gorm:"not null"` // path in the web app
	Read      bool        `json:"read" gorm:"not null;default:false"`
	CreatedAt time.Time   `json:"created_at"`
}

// NotificationMark is the state of a card as last seen by the notifier. The row
// with ItemID 0 says that the first run has happened.
type NotificationMark struct {
	ID     uint   `gorm:"primaryKey"`
	ItemID uint   `gorm:"uniqueIndex;not null"`
	State  string `gorm:"not null"`
}
