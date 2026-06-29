# Read-Only Session Gateway

> Version: 1.0
> Date: 2026-06-22
> Package: `github.com/chenhg5/cc-connect/internal/sessiongateway`

## 1. Architecture

```
Client (WebSocket)
  │ Authorization: Bearer <token>
  ▼
Gateway
  ├── Authenticator (constant-time token comparison)
  ├── SessionValidator (checks session exists)
  ├── EventSubscriber (subscribes to Hub events)
  └── Per-connection: write pump + read pump + event forwarder
```

## 2. Protocol (v1)

### Server → Client

```
hello           {type, protocol_version:1, read_only:true, resume_supported:false}
subscribed      {type, project, session_id}
session_event   {type, event: {version, project_id, session_id, seq, event_type, payload}}
error           {type, code, message}
```

### Client → Server

```
subscribe       {type, project, session_id}
ping            → pong
(send_message, resolve_permission, allow, deny, ...) → error(read_only_gateway)
```

## 3. Security

- `Authorization: Bearer <token>` header, constant-time comparison
- Loopback-only: `127.0.0.1` or `localhost` enforced at construction
- Sensitive field filter: ToolInputRaw, command, prompt, api_key, token, authorization, reply_ctx, context_token, file_content, user_id are stripped from payloads
- Token never logged or sent in URL query

## 4. Subscription Rules

- One (ProjectKey, SessionID) per WebSocket connection
- No wildcards
- SessionValidator confirms existence
- Disconnect → immediate Unsubscribe

## 5. Files

```
internal/sessiongateway/
├── types.go       # EventSubscriber, Subscription, GatewayEvent
├── protocol.go    # JSON message types, error codes
├── auth.go        # Authenticator (Bearer token, constant-time)
├── connection.go  # Gateway, connState, writePump, readPump, eventForwarder
└── session_gateway_test.go  # 18 tests
```
