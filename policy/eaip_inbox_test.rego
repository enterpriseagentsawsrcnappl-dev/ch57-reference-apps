package eaip.inbox_test

import rego.v1

import data.eaip.inbox

readers := {"tenant-a": ["reviewer-1", "reader-2"]}

inbox_input(action, principal, recipient) := {
	"principal": principal,
	"action": action,
	"resource": {"tenant_id": "tenant-a", "recipient": recipient},
}

test_reader_can_list_read_and_count_their_own_inbox if {
	principal := {"tenant_id": "tenant-a", "subject": "reviewer-1"}
	actions := {"approval:inbox:list", "approval:inbox:read", "approval:inbox:count"}
	every action in actions {
		result := inbox.allow with input as inbox_input(action, principal, "reviewer-1")
			with data.eaip.inbox_readers as readers
		result.allow == true
		result.reason == "inbox_read_permitted"
		is_string(result.decision_id)
	}
}

test_reader_cannot_read_another_recipients_inbox if {
	result := inbox.allow with input as inbox_input(
		"approval:inbox:read",
		{"tenant_id": "tenant-a", "subject": "reader-2"}, "reviewer-1",
	)
		with data.eaip.inbox_readers as readers
	result.allow == false
}

test_subject_that_is_not_a_reader_is_denied if {
	result := inbox.allow with input as inbox_input(
		"approval:inbox:count",
		{"tenant_id": "tenant-a", "subject": "user-9"}, "user-9",
	)
		with data.eaip.inbox_readers as readers
	result.allow == false
}

test_reader_from_another_tenant_is_denied if {
	result := inbox.allow with input as inbox_input(
		"approval:inbox:list",
		{"tenant_id": "tenant-b", "subject": "reviewer-1"}, "reviewer-1",
	)
		with data.eaip.inbox_readers as readers
	result.allow == false
}

test_inbox_visibility_never_grants_approval_authority if {
	result := inbox.allow with input as inbox_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"}, "reviewer-1",
	)
		with data.eaip.inbox_readers as readers
	result.allow == false
}

test_inbox_denied_with_empty_subject if {
	result := inbox.allow with input as inbox_input(
		"approval:inbox:list",
		{"tenant_id": "tenant-a", "subject": ""}, "",
	)
		with data.eaip.inbox_readers as {"tenant-a": [""]}
	result.allow == false
}
