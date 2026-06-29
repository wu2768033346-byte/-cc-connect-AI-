# Phase 4C-2D1 Agent Event Protocol Inventory

## Protocol Path (confirmed by code audit)

Claude Code stdout (JSONL frames)
→ bufio.Scanner (agent/claudecode/session.go:624)
→ JSON unmarshal into map[string]any
→ "tool_use" event type dispatch (line 649)
→ claudeSession constructs core.Event{Type: EventPermissionRequest} (line 824-830)
→ cs.events channel
→ Engine event loop (core/engine.go:4244)
→ pendingPermission creation

## Key Finding

REAL_WIRE_FORMAT: JSONL (newline-delimited JSON objects)
PROTOCOL_FORMAT=jsonl
FRAME_BOUNDARY=newline

PERMISSION_EVENT_DECODER_LOCATION=agent/claudecode/session.go:649-841
NO_STANDALONE_WIRE_DECODER=true
The permission event is NOT decoded from a standalone wire protocol. The
claudeSession struct IS the decoder, coupled to the process lifecycle.

PERMISSION_REQUEST_REQUIRED_FIELDS:
- "type": "tool_use" (the event type discriminator in the JSONL stream)
- item["name"]: tool name (string)
- item["input"]: tool input (map)
- requestID: from item["id"] or equivalent (string)

## Direct core.Event Construction

SIMULATOR_USES_RAW_PROTOCOL_FRAMES=false
SIMULATOR_DIRECTLY_CONSTRUCTS_CORE_PERMISSION_EVENT=true
Reason: The session.go parser is the only path. A synthetic wire frame would
need a running claudeSession process. For offline testing, constructing
core.EventPermissionRequest directly and passing it through the Engine's event
processing IS the correct protocol-adjacent approach — it tests the same code
paths that a real agent event would trigger.

## Offline Protocol Lab Scope

PROTOCOL_LAB_TESTS_PENDING_CREATION=true
PROTOCOL_LAB_TESTS_REQUEST_ID_MATCH=true
PROTOCOL_LAB_TESTS_TOOL_NAME_MATCH=true
PROTOCOL_LAB_TESTS_TOOL_INPUT_MATCH=true
PROTOCOL_LAB_TESTS_CANCEL_LIFECYCLE=true
PROTOCOL_LAB_TESTS_DUPLICATE_REQUEST=false (handled by pending state machine)
PROTOCOL_LAB_TESTS_MALFORMED_EVENT=false (type checking in session.go)
