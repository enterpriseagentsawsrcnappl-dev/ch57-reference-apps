package eaip.approval_test

import rego.v1

import data.eaip.approval

approvers := {"tenant-a": ["reviewer-1"]}

current_revision := {"tenant-a": "rev-7"}

approval_input(action, principal, resource) := {
	"principal": principal,
	"action": action,
	"resource": resource,
}

good_resource := {"tenant_id": "tenant-a", "requester": "user-1", "policy_revision": "rev-7"}

test_reviewer_can_approve_a_request_from_another_subject if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	result.allow == true
	result.reason == "approval_approve_permitted"
	is_string(result.decision_id)
}

test_requester_cannot_approve_their_own_request if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"},
		{"tenant_id": "tenant-a", "requester": "reviewer-1", "policy_revision": "rev-7"},
	)
		with data.eaip.approvers as {"tenant-a": ["reviewer-1"]}
		with data.eaip.policy_revision as "rev-7"
	result.allow == false
}

test_subject_that_is_not_a_reviewer_cannot_approve if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "user-2"}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	result.allow == false
}

test_reviewer_from_another_tenant_cannot_approve if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-b", "subject": "reviewer-1"},
		{"tenant_id": "tenant-a", "requester": "user-1", "policy_revision": "rev-7"},
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	result.allow == false
}

test_approval_bound_to_a_stale_policy_revision_is_denied if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"},
		{"tenant_id": "tenant-a", "requester": "user-1", "policy_revision": "rev-6"},
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	result.allow == false
}

test_approval_without_policy_revision_is_denied_even_if_data_is_unset if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"},
		{"tenant_id": "tenant-a", "requester": "user-1", "policy_revision": ""},
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as ""
	result.allow == false
}

test_missing_revision_data_fails_closed if {
	result := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
	result.allow == false
}

test_approval_denied_with_empty_tenant_or_subject if {
	empty_tenant := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "", "subject": "reviewer-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	empty_subject := approval.allow with input as approval_input(
		"approval:approve",
		{"tenant_id": "tenant-a", "subject": " "}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	empty_tenant.allow == false
	empty_subject.allow == false
}

test_reviewer_can_revoke_but_not_as_the_requester if {
	allowed := approval.allow with input as approval_input(
		"approval:revoke",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	denied := approval.allow with input as approval_input(
		"approval:revoke",
		{"tenant_id": "tenant-a", "subject": "user-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
		with data.eaip.policy_revision as "rev-7"
	allowed.allow == true
	allowed.reason == "approval_revoke_permitted"
	is_string(allowed.decision_id)
	denied.allow == false
}

test_reviewer_can_read_approval_detail_in_own_tenant if {
	result := approval.allow with input as approval_input(
		"approval:read",
		{"tenant_id": "tenant-a", "subject": "reviewer-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
	result.allow == true
	result.reason == "approval_read_permitted"
	is_string(result.decision_id)
}

test_non_reviewer_cannot_read_approval_detail if {
	result := approval.allow with input as approval_input(
		"approval:read",
		{"tenant_id": "tenant-a", "subject": "user-1"}, good_resource,
	)
		with data.eaip.approvers as approvers
	result.allow == false
}
