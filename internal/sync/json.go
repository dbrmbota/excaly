package sync

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

func validateJSONObject(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("scene must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var scene json.RawMessage
	if err := dec.Decode(&scene); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after scene object")
	}
	return nil
}

func formatJSON(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func cloneBytes(b json.RawMessage) json.RawMessage {
	if b == nil {
		return nil
	}
	clone := make(json.RawMessage, len(b))
	copy(clone, b)
	return clone
}
