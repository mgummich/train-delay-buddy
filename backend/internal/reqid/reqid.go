package reqid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
)

type contextKey struct{}

// New generates a 128-bit cryptographically random hex request identifier.
func New() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("reqid.New: crypto/rand failed: " + err.Error())
	}
	var out [32]byte
	hex.Encode(out[:], raw[:])
	return string(out[:])
}

func Set(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

func Get(ctx context.Context) string {
	if v, ok := ctx.Value(contextKey{}).(string); ok {
		return v
	}
	return ""
}
