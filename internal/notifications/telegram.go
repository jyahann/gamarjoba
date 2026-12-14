// Package notifications contains transport-neutral input and response DTOs.
package notifications

// ChatType identifies the Telegram chat category without exposing adapter types.
type ChatType string

const (
	ChatPrivate    ChatType = "private"
	ChatGroup      ChatType = "group"
	ChatSupergroup ChatType = "supergroup"
	ChatChannel    ChatType = "channel"
	ChatUnknown    ChatType = "unknown"
)

// MessageKind describes only the message forms understood by the application.
type MessageKind string

const (
	MessageText        MessageKind = "text"
	MessageDocument    MessageKind = "document"
	MessageUnsupported MessageKind = "unsupported"
)

// Actor is mutable Telegram identity metadata.
type Actor struct {
	TelegramUserID int64
	Username       string
	FirstName      string
	LastName       string
	LanguageCode   string
}

// Chat is the conversation that produced an update.
type Chat struct {
	ID   int64
	Type ChatType
}

// Message is the minimal inbound message. Text exists only in memory and is
// never part of the durable update ledger.
type Message struct {
	Kind     MessageKind
	Text     string
	Document *Document
}

// Document is metadata declared by Telegram. Content is downloaded separately.
type Document struct {
	FileID       string
	FileUniqueID string
	OriginalName string
	DeclaredMIME string
	DeclaredSize int64
}

// IncomingUpdate is the application-facing normalized update.
type IncomingUpdate struct {
	ID      int64
	Kind    string
	Actor   Actor
	Chat    Chat
	Message Message
}

// OutgoingMessage is a transport-neutral Telegram response action.
type OutgoingMessage struct {
	ChatID int64
	Text   string
}
