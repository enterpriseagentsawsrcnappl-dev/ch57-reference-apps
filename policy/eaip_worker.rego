# Worker re-authorization immediately before a tool side effect.
# Input contract (typed, small, explicit):
#   input.principal.tenant_id, input.principal.subject   verified tenant and subject
#   input.action                                          "tool:execute"
#   input.resource.tenant_id, input.resource.requester,
#   input.resource.task_id                                trusted task record values
package eaip.worker

import rego.v1

# The Python and Go clients require a decision_id in every decision object.
# uuid.rfc4122 gives each evaluation a fresh identifier for audit correlation.
allow := object.union(decision_result, {"decision_id": uuid.rfc4122("eaip.worker.allow")})

default decision_result := {"allow": false, "reason": "default_deny"}

decision_result := {"allow": true, "reason": "tool_execute_permitted"} if {
	input.action == "tool:execute"
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	input.resource.requester == input.principal.subject
	trim_space(input.resource.task_id) != ""
}

valid_identity if {
	trim_space(input.principal.tenant_id) != ""
	trim_space(input.principal.subject) != ""
}
