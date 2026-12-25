// Package jsonx contains a small JSON marshaling helper that does not escape
// HTML characters, so Cyrillic text and URLs stay readable in logs and
// --dry-run output.
package jsonx

import (
	"bytes"
	"encoding/json"
)

// Marshal returns compact JSON for v without escaping '<', '>' and '&'.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
