package domain

type ProcessMessageArgs struct {
	TenantID  string `json:"tenant_id"`
	UserID    string `json:"user_id"`
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
}

func (ProcessMessageArgs) Kind() string { return "process_message" }
