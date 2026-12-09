package backup

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	testGuest  = "aaaaaaaa-1111-4222-8333-444444444444"
	testBackup = "bbbbbbbb-1111-4222-8333-444444444444"
	testNode   = "cccccccc-1111-4222-8333-444444444444"
)

func testHeader(t *testing.T) Header {
	t.Helper()
	def, err := json.Marshal(replication.Definition{Kind: "vm", MACAddresses: []string{}, Bridges: []string{},
		VM: &models.VM{ID: testGuest, Name: "web", Disks: []models.VMDisk{{Slot: 0, Pool: "tank", PoolType: "zfs", SizeBytes: 1 << 24}}}})
	if err != nil {
		t.Fatal(err)
	}
	return Header{Format: 1, BackupID: testBackup, GuestID: testGuest, Kind: "vm", Name: "web",
		Created: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC), NodeID: testNode, NodeName: "smith", Version: "0.3.0-dev+x",
		Snapshot: "skep-backup-" + testBackup, Datasets: []models.BackupDataset{{Role: "root", Type: "filesystem", Pool: "tank"},
			{Role: "disk0", Type: "volume", Pool: "tank"}}, Definition: def}
}

// writeFile writes a file whose parts are the given streams.
func writeFile(t *testing.T, h Header, streams ...[]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := NewWriter(&out, h)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range streams {
		n, err := w.WritePart(PartHeader{Role: h.Datasets[i].Role, Type: h.Datasets[i].Type}, func(w io.Writer) error {
			_, err := w.Write(s)
			return err
		})
		if err != nil || n != int64(len(s)) {
			t.Fatalf("part %d: %d bytes, %v", i, n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// readAll reads a whole file and returns its streams.
func readAll(b []byte) (Header, [][]byte, error) {
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		return Header{}, nil, err
	}
	var out [][]byte
	for {
		_, part, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return r.Header(), out, err
		}
		s, err := io.ReadAll(part)
		if err != nil {
			return r.Header(), out, err
		}
		out = append(out, s)
	}
	return r.Header(), out, r.Close()
}

func reason(err error) string {
	var fe *FormatError
	if errors.As(err, &fe) {
		return fe.Reason
	}
	return ""
}

func streams() [][]byte {
	big := bytes.Repeat([]byte("0123456789abcdef"), (MaxChunk+MaxChunk/2)/16) // two chunks
	return [][]byte{[]byte("a filesystem's stream"), big}
}

// V3 (D5, D7): a written file reads back as the same header and streams.
func TestFormatRoundTrip(t *testing.T) {
	h := testHeader(t)
	s := streams()
	b := writeFile(t, h, s...)
	got, parts, err := readAll(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.BackupID != h.BackupID || got.Name != h.Name || !got.Created.Equal(h.Created) || len(parts) != 2 ||
		!bytes.Equal(parts[0], s[0]) || !bytes.Equal(parts[1], s[1]) {
		t.Fatalf("read back %+v with %d parts", got, len(parts))
	}
	if hh, err := ReadHeader(bytes.NewReader(b)); err != nil || hh.GuestID != testGuest {
		t.Fatalf("ReadHeader: %v %v", hh, err)
	}
}

// V3: every single-byte change, a byte appended and a short file are
// refused, each with its reason.
func TestFormatRefusesChanges(t *testing.T) {
	h := testHeader(t)
	s := streams()
	b := writeFile(t, h, s...)
	hdrLen := int(binary.BigEndian.Uint64(b[len(Magic):]))
	hdrAt := len(Magic) + 8
	part0At := hdrAt + hdrLen // the first part header's length
	ph0Len := int(binary.BigEndian.Uint32(b[part0At:]))
	chunk0At := part0At + 4 + ph0Len // the first chunk's length
	data0At := chunk0At + 4
	sum0At := data0At + len(s[0]) + 4 // after the data and the zero length
	trailerAt := len(b) - len(TrailerMagic) - 32*(2+2)
	nameAt := hdrAt + bytes.Index(b[hdrAt:hdrAt+hdrLen], []byte(`"web"`)) + 1
	cases := []struct {
		name string
		at   int
		want string
	}{
		{"the magic", 3, models.ReasonInvalid},
		{"the header's length, larger than the bounds", len(Magic), models.ReasonInvalid},
		{"a letter of the header's name", nameAt, models.ReasonChecksum},
		{"a brace of the header", hdrAt, models.ReasonInvalid},
		{"a part header", part0At + 6, models.ReasonInvalid},
		{"a chunk's length", chunk0At, models.ReasonInvalid},
		{"a chunk's data", data0At + 2, models.ReasonChecksum},
		{"a part's checksum", sum0At + 5, models.ReasonChecksum},
		{"the trailer's magic", trailerAt + 2, models.ReasonChecksum},
		{"the trailer's header checksum", trailerAt + len(TrailerMagic) + 1, models.ReasonChecksum},
		{"the trailer's part checksum", trailerAt + len(TrailerMagic) + 33, models.ReasonChecksum},
		{"the trailer's file checksum", len(b) - 1, models.ReasonChecksum},
	}
	for _, c := range cases {
		changed := bytes.Clone(b)
		changed[c.at] ^= 0x80
		if c.name == "a letter of the header's name" {
			changed[c.at] = 'x' // still a valid name: only the checksum tells
		}
		_, _, err := readAll(changed)
		if err == nil || reason(err) != c.want {
			t.Errorf("%s: %v (reason %q), want %s", c.name, err, reason(err), c.want)
		}
	}
	if _, _, err := readAll(append(bytes.Clone(b), 0)); reason(err) != models.ReasonChecksum || !strings.Contains(err.Error(), "after its trailer") {
		t.Errorf("a byte appended: %v", err)
	}
	for _, cut := range []int{len(b) / 2, len(b) - 1, data0At + 1, 5} {
		if _, _, err := readAll(b[:cut]); reason(err) != models.ReasonTruncated {
			t.Errorf("cut at %d: %v", cut, err)
		}
	}
}

// V3: a changed chunk is never handed on in full: the reader of a part
// whose checksum fails does not get the part's last bytes.
func TestFormatHoldsBackTheLastChunk(t *testing.T) {
	h := testHeader(t)
	s := streams()
	b := writeFile(t, h, s...)
	b[len(b)-200] ^= 1 // in disk0's last chunk
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	_, p0, _ := r.Next()
	if _, err := io.ReadAll(p0); err != nil {
		t.Fatal(err)
	}
	_, p1, _ := r.Next()
	got, err := io.ReadAll(p1)
	if reason(err) != models.ReasonChecksum || !strings.Contains(err.Error(), "disk0") || len(got) > MaxChunk {
		t.Fatalf("read %d bytes of disk0, %v", len(got), err)
	}
}

// V3: lengths over the bounds are refused before anything that size is
// allocated; format 2 is refused with B19's text.
func TestFormatBoundsAndNewerFormat(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(Magic)
	binary.Write(&b, binary.BigEndian, uint64(1)<<40)
	if _, err := ReadHeader(&b); reason(err) != models.ReasonInvalid {
		t.Errorf("a 1 TiB header: %v", err)
	}
	h := testHeader(t)
	file := writeFile(t, h, streams()...)
	hdrLen := int(binary.BigEndian.Uint64(file[len(Magic):]))
	chunkAt := len(Magic) + 8 + hdrLen + 4 + int(binary.BigEndian.Uint32(file[len(Magic)+8+hdrLen:]))
	big := bytes.Clone(file)
	binary.BigEndian.PutUint32(big[chunkAt:], MaxChunk+1)
	if _, _, err := readAll(big); reason(err) != models.ReasonInvalid || !strings.Contains(err.Error(), "out of bounds") {
		t.Errorf("a chunk over 1 MiB: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{"format": 2, "anything": "new"})
	if _, err := ParseHeader(raw); reason(err) != models.ReasonFormat ||
		err.Error() != "this backup's format 2 is newer than this build reads (1)" {
		t.Errorf("format 2: %v", err)
	}
	if _, err := ReadHeader(strings.NewReader("skep-backup 2\n")); reason(err) != models.ReasonFormat {
		t.Errorf("magic of format 2: %v", err)
	}
	extra := testHeader(t)
	m := map[string]any{}
	raw, _ = json.Marshal(extra)
	_ = json.Unmarshal(raw, &m)
	m["unknown"] = 1
	raw, _ = json.Marshal(m)
	if _, err := ParseHeader(raw); reason(err) != models.ReasonInvalid {
		t.Errorf("an unknown field: %v", err)
	}
	for name, change := range map[string]func(*Header){
		"kind":     func(h *Header) { h.Kind = "zone" },
		"ID":       func(h *Header) { h.GuestID = "x" },
		"role":     func(h *Header) { h.Datasets[1].Role = "disk9" },
		"snapshot": func(h *Header) { h.Snapshot = "skep-repl-1" },
		"order":    func(h *Header) { h.Datasets[0], h.Datasets[1] = h.Datasets[1], h.Datasets[0] },
	} {
		bh := testHeader(t)
		change(&bh)
		raw, _ := json.Marshal(bh)
		if _, err := ParseHeader(raw); reason(err) != models.ReasonInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
}
