package ingest

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestEfoytaCaptureUnmarshalsIntoRecord guards the contract between the
// committed efoyta capture artifact and the record type the publisher
// consumes. Regenerate the artifact with server/scripts/efoyta/capture.py
// whenever this test fails.
func TestEfoytaCaptureUnmarshalsIntoRecord(t *testing.T) {
	path := filepath.Join("..", "..", "scripts", "efoyta", "data", "efoyta_capture.jsonl")
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open capture: %v", err)
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<24)

	seen := make(map[string]struct{})
	lines := 0
	for scanner.Scan() {
		lines++
		var envelope struct {
			ExternalKey string         `json:"external_key"`
			Record      Record         `json:"record"`
			Raw         map[string]any `json:"raw"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			t.Fatalf("line %d: unmarshal into ingest.Record: %v", lines, err)
		}
		if envelope.Record.SourceKey != envelope.ExternalKey {
			t.Fatalf("line %d: record SourceKey %q != envelope key %q", lines, envelope.Record.SourceKey, envelope.ExternalKey)
		}
		if envelope.Record.Name == "" {
			t.Fatalf("line %d: empty record name", lines)
		}
		if !reflect.DeepEqual(envelope.Record.Raw, envelope.Raw) {
			t.Fatalf("line %d: record.Raw does not match envelope raw", lines)
		}
		if _, dup := seen[envelope.ExternalKey]; dup {
			t.Fatalf("line %d: duplicate external key %q", lines, envelope.ExternalKey)
		}
		seen[envelope.ExternalKey] = struct{}{}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan capture: %v", err)
	}
	if lines == 0 {
		t.Fatal("capture contains no records")
	}
}
