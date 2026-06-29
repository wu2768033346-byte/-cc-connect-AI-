package identity

import (
	"crypto/rand"
	"encoding/hex"
)

// NewPermissionIdentity creates a PermissionIdentity with a random opaque ID.
// The agentRequestID is the agent-provided request ID (from Event.RequestID).
func NewPermissionIdentity(session SessionIdentity, turn TurnID, agentRequestID string) (PermissionIdentity, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return PermissionIdentity{}, err
	}
	return PermissionIdentity{
		ID:             PermissionRequestID(hex.EncodeToString(b[:])),
		Session:        session,
		Turn:           turn,
		AgentRequestID: agentRequestID,
	}, nil
}

// NewPermissionIdentityDeterministic creates a PermissionIdentity with a
// deterministic ID for testing. seq is embedded in the ID.
func NewPermissionIdentityDeterministic(session SessionIdentity, turn TurnID, agentRequestID string, seq int) PermissionIdentity {
	b := make([]byte, 16)
	b[15] = byte(seq)
	b[14] = byte(seq >> 8)
	return PermissionIdentity{
		ID:             PermissionRequestID(hex.EncodeToString(b)),
		Session:        session,
		Turn:           turn,
		AgentRequestID: agentRequestID,
	}
}
