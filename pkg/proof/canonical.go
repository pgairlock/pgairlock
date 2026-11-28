package proof

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

// CanonicalJSON encodes v with object keys sorted, no insignificant
// whitespace and no HTML escaping. Numbers keep their JSON literal form
// (as produced by encoding/json for Go values). A json.RawMessage or []byte
// holding JSON is re-canonicalized.
func CanonicalJSON(v any) ([]byte, error) {
	var raw []byte
	switch t := v.(type) {
	case json.RawMessage:
		raw = t
	case []byte:
		raw = t
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("canonical json: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("canonical json: trailing data after the first value")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil { // maps encode with sorted keys
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// FileSHA returns "sha256:<hex>" of raw file bytes.
func FileSHA(b []byte) string { return sha256Hex(b) }

// Digest returns sha256 of the canonical JSON of p without the proof_digest field.
func Digest(p Proof) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	delete(m, "proof_digest")
	c, err := CanonicalJSON(m)
	if err != nil {
		return "", err
	}
	return sha256Hex(c), nil
}
