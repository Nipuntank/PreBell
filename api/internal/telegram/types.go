package telegram

// Subset of the Bot API types PreBell uses.

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	EditedMessage *Message       `json:"edited_message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private | group | supergroup | channel
}

type Message struct {
	MessageID int64  `json:"message_id"`
	From      *User  `json:"from,omitempty"`
	Chat      Chat   `json:"chat"`
	Date      int64  `json:"date"`
	Text      string `json:"text,omitempty"`
	// ReplyMarkup is the message's inline keyboard (present on callback_query.message).
	ReplyMarkup *InlineKeyboardMarkup `json:"reply_markup,omitempty"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
}

type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// OutMessage is one message to send. Text is Telegram HTML unless PlainText.
type OutMessage struct {
	ChatID    int64
	Text      string
	PlainText bool
	Markup    *InlineKeyboardMarkup
}

// Commands is the bot menu (setMyCommands), PROJECT_SCOPE.md §10.5.
var Commands = []BotCommand{
	{"portfolio", "Value, day P&L, top movers"},
	{"mf", "Mutual funds with value and gain"},
	{"quote", "Live price: /quote INFY"},
	{"more", "Full analysis: /more INFY"},
	{"star", "Add to review list: /star INFY"},
	{"unstar", "Remove from review list: /unstar INFY"},
	{"starred", "Review list"},
	{"gold", "Gold and silver rates"},
	{"nifty", "Nifty, Sensex, Bank Nifty"},
	{"market", "Market status and global cues"},
	{"holidays", "Upcoming market holidays"},
	{"brief", "Send the brief now"},
	{"premarket", "Today's pre-market outlook"},
	{"mute", "Pause alerts: /mute 2h"},
	{"unmute", "Resume alerts"},
	{"settings", "Alert settings on the website"},
	{"stop", "Disconnect Telegram"},
}
