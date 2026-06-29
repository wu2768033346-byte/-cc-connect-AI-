# Agent Text and Tool Event Instrumentation

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/minimal-turn-events (will become feature/agent-text-tool-events)

## 1. New Event Types

### text.delta
- Published per streaming text chunk from the agent
- Payload: `TextDeltaPayload{Sequence uint64, Bytes int}`
- No actual text content in payload
- High-frequency, normal priority (droppable under backpressure)

### text.completed
- Published once per turn, after all text deltas
- Payload: `TextCompletedPayload{TotalBytes int}`
- No accumulated text content in payload

### tool.started
- Published when agent begins executing a tool
- Payload: `ToolStartedPayload{ToolCallID string, ToolName string}`
- Returns a turn-scoped toolCallID for correlation
- No command arguments or file paths

### tool.progress
- Available for streaming tool output (not wired yet — future)
- Payload: `ToolProgressPayload{ToolCallID string, ChunkBytes int}`

### tool.finished
- Published when tool execution completes
- Payload: `ToolFinishedPayload{ToolCallID string, Success bool, ExitCode *int, TotalBytes int}`
- No output text content in payload

## 2. Event Mapping

| Agent Event | Hub Event | Location |
|------------|-----------|----------|
| EventText | text.delta | `engine.go:4823` |
| EventResult | text.completed | `engine.go:5040` |
| EventToolUse | tool.started | `engine.go:4650` |
| EventToolResult | tool.finished | `engine.go:4777` |

## 3. Tool Call Tracking

- Per-turn counter: `tool-1`, `tool-2`, `tool-3` ...
- Protected by `turnInstrumentation.mu sync.Mutex`
- Cleared on turn completion
- No cross-turn leakage

## 4. Typical Event Sequence

```
turn.started
text.delta (seq=0, bytes=100)
text.delta (seq=1, bytes=50)
tool.started (callID=tool-1, name=Bash)
tool.finished (callID=tool-1, success=true, exitCode=0, totalBytes=500)
text.delta (seq=2, bytes=200)
text.completed (totalBytes=350)
turn.completed (outcome=completed, durationMs=1234)
```

## 5. Safety

- All payloads carry metadata only (byte counts, tool names, exit codes)
- Zero text content, command text, file paths, or tokens in payloads
- Publishing failures are non-fatal
- Normal events (text.delta, tool.progress) drop silently
- Boundary events (text.completed, tool.started, tool.finished) log warnings
