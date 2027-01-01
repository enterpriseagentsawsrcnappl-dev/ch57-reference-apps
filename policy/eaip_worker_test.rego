package eaip.worker_test

import rego.v1

import data.eaip.worker

worker_input(overrides) := object.union(
	{
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "tool:execute",
		"resource": {"tenant_id": "tenant-a", "requester": "user-1", "task_id": "task-1"},
	},
	overrides,
)

test_tool_execute_allowed_for_matching_tenant_subject_and_requester if {
	result := worker.allow with input as worker_input({})
	result.allow == true
	result.reason == "tool_execute_permitted"
	is_string(result.decision_id)
}

test_tool_execute_denied_on_tenant_mismatch if {
	result := worker.allow with input as worker_input({"resource": {"tenant_id": "tenant-b", "requester": "user-1", "task_id": "task-1"}})
	result.allow == false
}

test_tool_execute_denied_on_requester_mismatch if {
	result := worker.allow with input as worker_input({"resource": {"tenant_id": "tenant-a", "requester": "user-2", "task_id": "task-1"}})
	result.allow == false
}

test_tool_execute_denied_on_wrong_action if {
	result := worker.allow with input as worker_input({"action": "task:read"})
	result.allow == false
}

test_tool_execute_denied_with_empty_tenant if {
	result := worker.allow with input as worker_input({"principal": {"tenant_id": "   ", "subject": "user-1"}})
	result.allow == false
}

test_tool_execute_denied_with_empty_subject if {
	result := worker.allow with input as worker_input({"principal": {"tenant_id": "tenant-a", "subject": ""}})
	result.allow == false
}

test_tool_execute_denied_without_task_id if {
	result := worker.allow with input as worker_input({"resource": {"tenant_id": "tenant-a", "requester": "user-1", "task_id": ""}})
	result.allow == false
}

test_unknown_input_is_denied_by_default if {
	result := worker.allow with input as {}
	result.allow == false
	result.reason == "default_deny"
	is_string(result.decision_id)
}
