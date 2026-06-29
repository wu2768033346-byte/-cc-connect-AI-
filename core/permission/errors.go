package permission

import "errors"

// Sentinel errors for typed matching. Do NOT match on error strings.
var (
	ErrInvalidIdentity   = errors.New("permission: invalid identity")
	ErrDuplicatePermission = errors.New("permission: duplicate permission request ID")
	ErrNotFound           = errors.New("permission: permission request not found")
	ErrSessionMismatch    = errors.New("permission: session identity mismatch")
	ErrProjectMismatch    = errors.New("permission: project mismatch")
	ErrAlreadyResolving   = errors.New("permission: already resolving")
	ErrAlreadyResolved    = errors.New("permission: already resolved")
	ErrExpired            = errors.New("permission: permission request has expired")
	ErrCancelled          = errors.New("permission: permission request has been cancelled")
	ErrInvalidDecision    = errors.New("permission: invalid decision")
	ErrInvalidClaim       = errors.New("permission: invalid resolution claim")
	ErrRegistryClosed     = errors.New("permission: registry is closed")
	ErrNotPending         = errors.New("permission: request is not in pending state")
)
