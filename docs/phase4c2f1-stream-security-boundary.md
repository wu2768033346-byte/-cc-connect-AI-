# Phase 4C-2F1: Stream Security Boundary

## Design Principles

The extracted stream consumer is a **production-internal function** that reads JSONL from an `io.Reader` and emits `*core.Event` via a callback. It does NOT:
- Accept network connections
- Expose an HTTP/gRPC endpoint
- Read from remote sources
- Accept user-submitted JSONL
- Bypass agent process identity
- Access Engine pending directly

## Boundary Assertions

STREAM_READER_EXPOSED_OVER_NETWORK=false
STREAM_READER_EXPOSED_TO_WEIXIN=false
STREAM_READER_EXPOSED_TO_GATEWAY=false
REMOTE_USER_CAN_SUBMIT_JSONL=false
NEW_PRODUCTION_EVENT_SOURCE_CREATED=false
TEST_STREAM_ENTRYPOINT_PRODUCTION_REACHABLE=false

## Build Tag Strategy

STREAM_CONSUMER_IS_PRODUCTION_INTERNAL=true
  (consumeAgentEventStream lives in agent/claudecode/ as a regular .go file.
   It is called by the production readLoop. It must be in the production binary.)

ARBITRARY_READER_TEST_WRAPPER_BUILD_TAGGED=true
  (Test harnesses that construct synthetic io.Reader and pass to consumeAgentEventStream
   are gated by //go:build integrationtest. Production code never constructs test readers.)

PRODUCTION_BUILD_USES_INTEGRATIONTEST_TAG=false
  (Confirmed: no production build or deployment uses -tags=integrationtest.)

## Call Graph

### Production Path
```
cmd/cc-connect/main.go
  → Engine.Start() / Engine.ReceiveMessage()
    → claudecode.StartSession()
      → newClaudeSession()
        → cmd.Start() → stdout pipe
        → go readLoop(stdout, ...)
          → consumeAgentEventStream(ctx, stdout, cs.emitEvent)
            → decodeAgentFrame → extract → adapt → switch dispatch
            → emit(*core.Event) → cs.events <- evt
```

### Test Path (integrationtest only)
```
TestConsumeAgentEventStream_*
  → consumeAgentEventStream(ctx, strings.NewReader(syntheticJSONL), captureEmit)
    → same production code path
```

## Attack Surface Analysis

| Vector | Production | Test (integrationtest) |
|--------|-----------|----------------------|
| Network input | No | No |
| File input | No (stdout pipe only) | No (in-memory reader only) |
| User-submitted JSONL | No | No |
| WeChat input | No | No |
| Gateway input | No | No |
| Direct Engine access | No (emit callback only) | No (capture callback only) |
| Bypass agent identity | No (started by agent process) | No (synthetic reader, no agent) |

## Comparison with Current State

The current code already has `decodeAgentFrame` and `adaptToolUseToPermissionEvent` extracted as standalone functions (agent_frame_decoder.go). These are already importable by any package that imports claudecode. The extracted `consumeAgentEventStream` would live in the same package with the same visibility — no NEW surface is created.

## Production Code Changes

The only production file change is in session.go:
- readLoop replaces its inline scanner loop with a call to consumeAgentEventStream
- The scanner. Buffer parameters, ScanLines, error handling, and emit behavior all move into the extracted function without modification
- No new imports, no new types, no new exported API (function is lowercase/unexported)
