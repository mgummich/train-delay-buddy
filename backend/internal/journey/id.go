package journey

import (
	"crypto/rand"
	"encoding/base32"
)

// lowerBase32 encodes directly to lowercase a–z2–7 without padding, avoiding intermediate uppercase allocations.
var lowerBase32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID generates a journey ID matching ^jrn_[0-9a-z]{26}$ in a single heap allocation.
func NewID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("journey.NewID: crypto/rand unavailable: " + err.Error())
	}
	var out [30]byte
	copy(out[:4], "jrn_")
	lowerBase32.Encode(out[4:], raw[:])
	return string(out[:])
}
