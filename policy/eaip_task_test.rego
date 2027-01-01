package eaip.task_test

import rego.v1

import data.eaip.task

test_task_create_allowed_for_requester_in_own_tenant if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:create",
		"resource": {"tenant_id": "tenant-a", "requester": "user-1"},
	}
	result.allow == true
	result.reason == "task_create_permitted"
	is_string(result.decision_id)
}

test_task_create_denied_when_requester_is_another_subject if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:create",
		"resource": {"tenant_id": "tenant-a", "requester": "user-2"},
	}
	result.allow == false
}

test_task_create_denied_on_tenant_mismatch if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:create",
		"resource": {"tenant_id": "tenant-b", "requester": "user-1"},
	}
	result.allow == false
}

test_task_read_allowed_only_for_the_requested_task_id if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:read",
		"resource": {"tenant_id": "tenant-a", "requested_task_id": "task-1", "task_id": "task-1"},
	}
	result.allow == true
	result.reason == "task_read_permitted"
	is_string(result.decision_id)
}

test_task_read_denied_when_record_differs_from_requested_task if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:read",
		"resource": {"tenant_id": "tenant-a", "requested_task_id": "task-1", "task_id": "task-2"},
	}
	result.allow == false
}

test_task_read_denied_on_tenant_mismatch if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-b", "subject": "user-1"},
		"action": "task:read",
		"resource": {"tenant_id": "tenant-a", "requested_task_id": "task-1", "task_id": "task-1"},
	}
	result.allow == false
}

test_task_denied_with_empty_subject if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": ""},
		"action": "task:read",
		"resource": {"tenant_id": "tenant-a", "requested_task_id": "task-1", "task_id": "task-1"},
	}
	result.allow == false
}

test_unlisted_task_action_is_denied if {
	result := task.allow with input as {
		"principal": {"tenant_id": "tenant-a", "subject": "user-1"},
		"action": "task:delete",
		"resource": {"tenant_id": "tenant-a", "requester": "user-1"},
	}
	result.allow == false
}
