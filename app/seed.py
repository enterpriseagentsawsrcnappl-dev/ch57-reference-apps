"""Synthetic demo data only. Sources are fictional files; ticket ids are fake."""

from __future__ import annotations

from app.store import Store

DOCUMENTS = [
    {
        "id": "doc-handbook", "source": "employee-handbook.md", "clearance": "general",
        "lines": [
            "Paid time off: full-time employees accrue 20 days of paid time off each year.",
            "Remote work policy: employees may work remotely up to three days each week.",
            "Parental leave: eligible employees receive 16 weeks of paid parental leave.",
            "Learning budget: each employee has an annual learning budget of 1,500 USD.",
        ],
    },
    {
        "id": "doc-expense", "source": "expense-policy.txt", "clearance": "general",
        "lines": [
            "Meal allowance: travel meals are capped at 75 USD per day.",
            "Travel receipts: receipts are required for any travel expense above 25 USD.",
            "Submission: submit expense reports within 30 days of the trip.",
        ],
    },
    {
        "id": "doc-incident", "source": "incident-runbook.html", "clearance": "general",
        "lines": [
            "Sev1 definition: a full customer-facing outage of a production service.",
            "Sev1 escalation window: page the on-call lead within 15 minutes of detection.",
        ],
    },
    {
        "id": "doc-faq", "source": "product-faq.md", "clearance": "general",
        "lines": [
            "Data residency: customer data stays in the EU region when the EU option is enabled.",
            "Availability objective: the standard availability objective for Acme Cloud is 99.9 percent.",
            "Model routing: model calls go only to approved providers; restricted data stays on offline models.",
        ],
    },
    {
        "id": "doc-security", "source": "security-policy.md", "clearance": "general",
        "lines": [
            "Security incident reporting: suspected security incidents must be reported within 1 hour of discovery.",
        ],
    },
    {
        "id": "doc-leadership", "source": "leadership-compensation.md", "clearance": "leadership",
        "lines": [
            "Leadership compensation bands: executive bands are set by the compensation committee.",
        ],
    },
]

TICKETS = [
    {"id": "TKT-0101", "seq": 1, "status": "open", "text": "TKT-0101 VPN outage reported by the sales team. Status: open."},
    {"id": "TKT-0102", "seq": 2, "status": "open", "text": "TKT-0102 Printer offline on floor 2 for the finance team. Status: open."},
    {"id": "TKT-0106", "seq": 3, "status": "delayed", "text": "TKT-0106 Payroll export delayed for the regional payroll run. Status: delayed."},
    {"id": "TKT-0107", "seq": 4, "status": "investigating", "text": "TKT-0107 Payment gateway latency reported by the checkout team. Status: investigating."},
]


def seed(store: Store) -> None:
    """Idempotent: upserts the synthetic corpus and tickets."""
    for doc in DOCUMENTS:
        store.put("document", doc["id"], doc)
    for ticket in TICKETS:
        store.put("ticket", ticket["id"], ticket)
