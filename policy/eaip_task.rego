# Task API authorization.
# task:create binds the requester to the verified subject.
# task:read is bound to the requested task ID: the record returned must be that task.
# Input contract:
#   input.principal.tenant_id, input.principal.subject
#   input.action                                 "task:create" | "task:read"
#   input.resource.tenant_id, input.resource.requester  (task:create)
#   input.resource.requested_task_id, input.resource.task_id  (task:read)
package eaip.task

import rego.v1

# The Python and Go clients require a decision_id in every decision object.
# uuid.rfc4122 gives each evaluation a fresh identifier for audit correlation.
allow := object.union(decision_result, {"decision_id": uuid.rfc4122("eaip.task.allow")})

default decision_result := {"allow": false, "reason": "default_deny"}

decision_result := {"allow": true, "reason": "task_create_permitted"} if {
	input.action == "task:create"
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	input.resource.requester == input.principal.subject
}

decision_result := {"allow": true, "reason": "task_read_permitted"} if {
	input.action == "task:read"
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	trim_space(input.resource.requested_task_id) != ""
	input.resource.task_id == input.resource.requested_task_id
}

valid_identity if {
	trim_space(input.principal.tenant_id) != ""
	trim_space(input.principal.subject) != ""
}
