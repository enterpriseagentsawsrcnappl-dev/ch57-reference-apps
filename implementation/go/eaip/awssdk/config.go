package awssdk

import (
	"errors"
	"fmt"

	"eaip/store"
)

// Environment variable names for table configuration. Table names are
// configuration, not secrets; credentials come only from the AWS credential chain.
const (
	EnvTaskTable        = "EAIP_TASK_TABLE"
	EnvIdempotencyTable = "EAIP_IDEMPOTENCY_TABLE"
	EnvOutboxTable      = "EAIP_OUTBOX_TABLE"
	EnvApprovalTable    = "EAIP_APPROVAL_TABLE"
	EnvInboxTable       = "EAIP_INBOX_TABLE"
	EnvInboxIndex       = "EAIP_INBOX_INDEX"
)

// Tables holds the configured table names.
type Tables struct {
	Task       store.Tables
	Approval   string
	Inbox      string
	InboxIndex string
}

// LoadTables reads table names through getenv. The task, idempotency and outbox
// tables are required. Approval and inbox tables are optional; when set, the
// corresponding adapters can be composed.
func LoadTables(getenv func(string) string) (Tables, error) {
	if getenv == nil {
		return Tables{}, errors.New("awssdk: getenv is required")
	}
	t := Tables{
		Task: store.Tables{
			Task:        getenv(EnvTaskTable),
			Idempotency: getenv(EnvIdempotencyTable),
			Outbox:      getenv(EnvOutboxTable),
		},
		Approval:   getenv(EnvApprovalTable),
		Inbox:      getenv(EnvInboxTable),
		InboxIndex: getenv(EnvInboxIndex),
	}
	if t.Task.Task == "" || t.Task.Idempotency == "" || t.Task.Outbox == "" {
		return Tables{}, fmt.Errorf("awssdk: %s, %s and %s are required", EnvTaskTable, EnvIdempotencyTable, EnvOutboxTable)
	}
	return t, nil
}
