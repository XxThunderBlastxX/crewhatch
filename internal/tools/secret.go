package tools

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"github.com/google/uuid"
)

// Box encrypts the keys of connected tools. A nil Box can't keep any.
type Box struct{ aead cipher.AEAD }

func NewBox(secret string) (*Box, error) {
	if secret == "" {
		return nil, nil
	}
	if len(secret) < 32 {
		return nil, errors.New("CREWHATCH_SECRET must be at least 32 characters. Make one with: openssl rand -hex 32")
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "crewhatch tool keys v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &Box{aead}, err
}

// seal ties the key to its connection, so a row can't be given another's key.
func (b *Box) seal(id uuid.UUID, text string) []byte {
	return b.aead.Seal(nil, nil, []byte(text), id[:])
}

func (b *Box) open(id uuid.UUID, data []byte) (string, error) {
	if b == nil {
		return "", mistake("This tool's key can't be read, because CREWHATCH_SECRET isn't set on the server any more.")
	}
	out, err := b.aead.Open(nil, nil, data, id[:])
	if err != nil {
		return "", mistake("This tool's key can't be read. If CREWHATCH_SECRET changed on the server, connect the tool again.")
	}
	return string(out), nil
}
