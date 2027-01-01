# Reviewer decisions on privileged-action approvals.
# A requester can never approve or revoke their own request (approver isolation).
# Reviewers come from the tenant-keyed data.eaip.approvers mapping.
# The approval must be bound to the active policy revision in data.eaip.policy_revision.
# Input contract:
#   input.principal.tenant_id, input.principal.subject
#   input.action                                   "approval:approve" | "approval:revoke" | "approval:read"
#   input.resource.tenant_id, input.resource.requester, input.resource.policy_revision
package eaip.approval

import rego.v1

# The Python and Go clients require a decision_id in every decision object.
# uuid.rfc4122 gives each evaluation a fresh identifier for audit correlation.
allow := object.union(decision_result, {"decision_id": uuid.rfc4122("eaip.approval.allow")})

default decision_result := {"allow": false, "reason": "default_deny"}

decision_result := {"allow": true, "reason": "approval_approve_permitted"} if {
	input.action == "approval:approve"
	reviewer_decision_allowed
}

decision_result := {"allow": true, "reason": "approval_revoke_permitted"} if {
	input.action == "approval:revoke"
	reviewer_decision_allowed
}

decision_result := {"allow": true, "reason": "approval_read_permitted"} if {
	input.action == "approval:read"
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	is_reviewer
}

reviewer_decision_allowed if {
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	trim_space(input.resource.requester) != ""
	input.resource.requester != input.principal.subject
	policy_revision_current
	is_reviewer
}

policy_revision_current if {
	trim_space(input.resource.policy_revision) != ""
	input.resource.policy_revision == data.eaip.policy_revision
}

is_reviewer if {
	some subject in data.eaip.approvers[input.principal.tenant_id]
	subject == input.principal.subject
}

valid_identity if {
	trim_space(input.principal.tenant_id) != ""
	trim_space(input.principal.subject) != ""
}
