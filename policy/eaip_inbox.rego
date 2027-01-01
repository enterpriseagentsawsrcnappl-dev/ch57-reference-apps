# Reviewer inbox visibility. Inbox access never grants approval or revocation authority.
# A reader sees only notifications addressed to their own verified subject.
# Readers come from the tenant-keyed data.eaip.inbox_readers mapping.
# Input contract:
#   input.principal.tenant_id, input.principal.subject
#   input.action                              "approval:inbox:list" | "approval:inbox:read" | "approval:inbox:count"
#   input.resource.tenant_id, input.resource.recipient
package eaip.inbox

import rego.v1

# The Python and Go clients require a decision_id in every decision object.
# uuid.rfc4122 gives each evaluation a fresh identifier for audit correlation.
allow := object.union(decision_result, {"decision_id": uuid.rfc4122("eaip.inbox.allow")})

default decision_result := {"allow": false, "reason": "default_deny"}

decision_result := {"allow": true, "reason": "inbox_read_permitted"} if {
	input.action in {"approval:inbox:list", "approval:inbox:read", "approval:inbox:count"}
	valid_identity
	input.resource.tenant_id == input.principal.tenant_id
	input.resource.recipient == input.principal.subject
	is_inbox_reader
}

is_inbox_reader if {
	some subject in data.eaip.inbox_readers[input.principal.tenant_id]
	subject == input.principal.subject
}

valid_identity if {
	trim_space(input.principal.tenant_id) != ""
	trim_space(input.principal.subject) != ""
}
