package identity

import (
	"crypto/rand"
	"encoding/hex"
)

// TurnIDGenerator produces unique TurnIDs.
type TurnIDGenerator interface {
	NewTurnID() (TurnID, error)
}

// cryptoGenerator uses crypto/rand to produce 128-bit random TurnIDs.
type cryptoGenerator struct{}

// NewCryptoGenerator returns a TurnIDGenerator backed by crypto/rand.
func NewCryptoGenerator() TurnIDGenerator {
	return &cryptoGenerator{}
}

func (g *cryptoGenerator) NewTurnID() (TurnID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return TurnID(hex.EncodeToString(b[:])), nil
}

// NewDeterministicGenerator returns a generator that produces sequential
// IDs for testing. Each call returns "turn-1", "turn-2", etc.
func NewDeterministicGenerator() TurnIDGenerator {
	return &deterministicGenerator{}
}

type deterministicGenerator struct {
	counter int
}

func (g *deterministicGenerator) NewTurnID() (TurnID, error) {
	g.counter++
	// Use a fixed-width hex format so all IDs have the same length.
	b := make([]byte, 16)
	b[15] = byte(g.counter)
	b[14] = byte(g.counter >> 8)
	return TurnID(hex.EncodeToString(b)), nil
}
