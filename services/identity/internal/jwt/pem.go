// Package jwt — PEM helpers. Kept in a separate file because they
// are pure encoding and have no business logic.
package jwt

import (
	"bytes"
	"encoding/pem"
	"errors"
)

// pemEncode wraps a DER blob in a PEM block with the given type.
func pemEncode(blockType string, der []byte) []byte {
	var buf bytes.Buffer
	_ = pem.Encode(&buf, &pem.Block{Type: blockType, Bytes: der})
	return buf.Bytes()
}

// pemDecode parses a single PEM block from the input.
func pemDecode(pemStr string) ([]byte, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("no pem block found")
	}
	return block.Bytes, nil
}
