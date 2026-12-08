package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// -replace: the first dataset's data frames are dropped by the caller,
// the substitute is written in their place before the end message, and
// the end message carries the substitute's count and SHA-256; the second
// dataset passes as it is.
func TestSubstituted(t *testing.T) {
	sub := bytes.Repeat([]byte{7}, 3<<20/2)
	var w bytes.Buffer
	first := 0
	msgs := []string{`{"type":"begin"}`, `{"type":"end","rel":"","bytes":5,"sha256":"aa"}`, `{"type":"begin","rel":"disk0"}`, `{"type":"end","rel":"disk0","bytes":9}`}
	var out []map[string]any
	for _, m := range msgs {
		b, err := substituted([]byte(m), &first, sub, &w)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		out = append(out, v)
	}
	sum := sha256.Sum256(sub)
	if out[1]["bytes"] != float64(len(sub)) || out[1]["sha256"] != hex.EncodeToString(sum[:]) || out[3]["bytes"] != float64(9) || first != 2 {
		t.Fatalf("messages = %v, first = %d", out, first)
	}
	var frames, data int
	for r := bytes.NewReader(w.Bytes()); r.Len() > 0; frames++ {
		bin, b, err := readFrame(r)
		if err != nil || !bin {
			t.Fatal(err)
		}
		data += len(b)
	}
	if frames != 2 || data != len(sub) {
		t.Fatalf("frames %d, bytes %d", frames, data)
	}
}
