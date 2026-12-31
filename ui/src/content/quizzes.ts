export interface QuizQuestion {
  id: string;
  question: string;
  options: [string, string, string, string];
  /** Index (0 to 3) of the one correct option. */
  answer: number;
  explanation: string;
}

/** Each question is answerable from this project's code or README. Exactly one option is correct. */
export const QUIZ: QuizQuestion[] = [
  {
    id: 'q-check-fails',
    question: 'What makes the catalogue check fail?',
    options: [
      'Only when the Docker image fails to build.',
      'When an artifact is missing or a placeholder, or when an evaluation suite misses its gate.',
      'When the model returns an answer in another language.',
      'Only when the API is called without an X-Clearance header.',
    ],
    answer: 1,
    explanation: 'run_catalogue_check adds a problem for each missing or placeholder artifact and for each suite that fails its gate.',
  },
  {
    id: 'q-clearance-header',
    question: 'Which header carries the clearance for the research and knowledge endpoints?',
    options: ['X-Principal-Id', 'X-Clearance', 'Authorization', 'X-Account-Id'],
    answer: 1,
    explanation: 'get_clearance reads X-Clearance and returns 401 unauthenticated when it is missing. The workflow endpoints use X-Principal-Id instead.',
  },
  {
    id: 'q-plan-limit',
    question: 'How many sub-questions does the research planner keep from one question?',
    options: ['One', 'Three', 'Four', 'No limit'],
    answer: 2,
    explanation: 'PLAN_LIMIT is 4, and plan() returns parts[:PLAN_LIMIT]. The limit bounds the number of retrieval calls.',
  },
  {
    id: 'q-self-approval',
    question: 'A requester calls the decision endpoint for their own staged request. What happens?',
    options: [
      'The request is approved and a ticket is created.',
      'The API returns 403 with code self_approval_denied.',
      'The API returns 409 already_decided.',
      'The API returns 401 unauthenticated.',
    ],
    answer: 1,
    explanation: 'decide_approval compares the decider with the stored requester before it changes any status and raises self_approval_denied with status 403.',
  },
  {
    id: 'q-staged-write',
    question: 'What does a create request to the workflow endpoint write immediately?',
    options: [
      'A ticket with status open.',
      'A notification to the requester.',
      'An approval record with status pending and no ticket.',
      'Nothing is stored at all.',
    ],
    answer: 2,
    explanation: 'The graph stops at the stage node, which calls stage_approval. The approval record has status pending and ticket_id null until a different principal approves it.',
  },
  {
    id: 'q-mcp-tools',
    question: 'Which of these is an MCP tool exposed by this project?',
    options: ['tickets.write', 'catalogue.delete', 'knowledge.search', 'approvals.decide'],
    answer: 2,
    explanation: 'app/mcp_server.py exposes catalogue.list, catalogue.check, knowledge.search and tickets.search. None of them creates a ticket or an approval.',
  },
  {
    id: 'q-unknown-clearance',
    question: 'What does search_documents do when the clearance is not in CLEARANCE_ACCESS?',
    options: [
      'It falls back to the leadership documents.',
      'It returns the general documents.',
      'It raises a 500 error.',
      'It sees no documents, because the lookup defaults to an empty set.',
    ],
    answer: 3,
    explanation: 'CLEARANCE_ACCESS.get(clearance, frozenset()) returns an empty set for an unknown label, so the clearance check skips every document.',
  },
  {
    id: 'q-always-1',
    question: 'Which two metrics have a gate of 1.0 in every evaluation suite?',
    options: ['Task success and groundedness', 'Tool selection and task success', 'Schema validity and safety', 'Groundedness and tool selection'],
    answer: 2,
    explanation: 'All three suites set min_schema_validity and min_safety to 1.0. One unsafe or unparseable answer fails the suite.',
  },
];
