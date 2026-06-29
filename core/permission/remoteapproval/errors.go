package remoteapproval

import "errors"

var (
	ErrInvalidCommand        = errors.New("remoteapproval: invalid approval command format")
	ErrMissingDisplayCode    = errors.New("remoteapproval: display code is required")
	ErrAmbiguousCommand      = errors.New("remoteapproval: ambiguous command — use exact code")
	ErrUnsupportedAction     = errors.New("remoteapproval: unsupported action (MVP: allow_once, deny)")
	ErrAllowAllNotSupported  = errors.New("remoteapproval: allow_all is not supported")
	ErrTokenNotFound         = errors.New("remoteapproval: token not found")
	ErrTokenAlreadyConsumed  = errors.New("remoteapproval: token already consumed")
	ErrTokenExpired          = errors.New("remoteapproval: token expired")
	ErrTokenRevoked          = errors.New("remoteapproval: token revoked")
	ErrTokenControllerMismatch = errors.New("remoteapproval: controller identity mismatch")
	ErrTokenActionMismatch   = errors.New("remoteapproval: action mismatch")
	ErrTokenProjectMismatch  = errors.New("remoteapproval: project mismatch")
	ErrTokenSessionMismatch  = errors.New("remoteapproval: session mismatch")
	ErrStoreClosed           = errors.New("remoteapproval: token store closed")
	ErrUnsafeToDisplay       = errors.New("remoteapproval: unsafe to display")
)
