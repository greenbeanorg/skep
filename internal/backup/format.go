// Package backup is guest backups on one agent (ADR 0014 B12, amendment 5;
// step 9a-3a): the backup file's format, the backup directory and its
// checks, guest.backup, the list of the files a directory holds, and
// guest.restore as a new guest.
package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The file, format 1 (D5): the magic line; the header's length (8 bytes,
// big-endian) and JSON; per dataset, the part header's length (4 bytes)
// and JSON, chunks of a 4-byte length and that many bytes ended by a zero
// length and the part's SHA-256; then the trailer: its magic line, the
// header's SHA-256, each part's, and the SHA-256 of every byte before the
// trailer. Nothing follows.
const (
	Magic        = "skep-backup 1\n"
	TrailerMagic = "skep-backup-end\n"
	Format       = 1
	// MaxHeader, MaxPartHeader and MaxChunk bound what is read before it
	// is allocated.
	MaxHeader     = 4 << 20
	MaxPartHeader = 64 << 10
	MaxChunk      = 1 << 20
	// FileSuffix ends every backup file's name; PartialSuffix one being
	// written.
	FileSuffix    = ".skepbak"
	PartialSuffix = ".partial"
)

// Header is the file's header (B12.1): what the file is, without its
// streams.
type Header struct {
	Format     int                    `json:"format"`
	BackupID   string                 `json:"backup_id"`
	GuestID    string                 `json:"guest_id"`
	Kind       string                 `json:"kind"`
	Name       string                 `json:"name"`
	Created    time.Time              `json:"created"`
	NodeID     string                 `json:"node_id"`
	NodeName   string                 `json:"node_name"`
	Version    string                 `json:"version"`
	Snapshot   string                 `json:"snapshot"`
	Datasets   []models.BackupDataset `json:"datasets"`
	Definition json.RawMessage        `json:"definition"`
}

// PartHeader opens one dataset's part.
type PartHeader struct {
	Role string `json:"role"`
	Type string `json:"type"`
}

// FormatError is a file the reader refuses: Reason is invalid, format,
// truncated or checksum; Part names the part, when one is concerned.
type FormatError struct {
	Reason, Part, Msg string
}

func (e *FormatError) Error() string {
	if e.Part != "" {
		return "the part " + e.Part + ": " + e.Msg
	}
	return e.Msg
}

func bad(reason, part, format string, args ...any) *FormatError {
	return &FormatError{Reason: reason, Part: part, Msg: fmt.Sprintf(format, args...)}
}

// RoleOf is a dataset's role from its name relative to the guest's top.
func RoleOf(rel string) string {
	if rel == "" {
		return "root"
	}
	return rel
}

// RelOf is the inverse of RoleOf.
func RelOf(role string) string {
	if role == "root" {
		return ""
	}
	return role
}

// Writer writes one backup file.
type Writer struct {
	w      io.Writer
	all    hash.Hash
	hdrSum []byte
	parts  [][]byte
	want   []models.BackupDataset
	buf    []byte
}

// NewWriter writes the magic line and the header.
func NewWriter(w io.Writer, h Header) (*Writer, error) {
	raw, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxHeader {
		return nil, errors.New("backup: the header is larger than 4 MiB")
	}
	all := sha256.New()
	bw := &Writer{w: io.MultiWriter(w, all), all: all, want: h.Datasets}
	sum := sha256.Sum256(raw)
	bw.hdrSum = sum[:]
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(raw)))
	return bw, bw.write([]byte(Magic), n[:], raw)
}

func (w *Writer) write(parts ...[]byte) error {
	for _, p := range parts {
		if _, err := w.w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

// WritePart writes the next dataset's part, its stream written by fn, and
// returns the stream's bytes.
func (w *Writer) WritePart(ph PartHeader, fn func(io.Writer) error) (int64, error) {
	i := len(w.parts)
	if i >= len(w.want) || w.want[i].Role != ph.Role || w.want[i].Type != ph.Type {
		return 0, errors.New("backup: a part out of the header's order")
	}
	raw, err := json.Marshal(ph)
	if err != nil {
		return 0, err
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(raw)))
	if err := w.write(n[:], raw); err != nil {
		return 0, err
	}
	if w.buf == nil {
		w.buf = make([]byte, 0, MaxChunk)
	}
	cw := &chunker{w: w, sum: sha256.New()}
	if err := fn(cw); err != nil {
		return cw.n, err
	}
	if err := cw.flush(); err != nil {
		return cw.n, err
	}
	sum := cw.sum.Sum(nil)
	binary.BigEndian.PutUint32(n[:], 0)
	if err := w.write(n[:], sum); err != nil {
		return cw.n, err
	}
	w.parts = append(w.parts, sum)
	return cw.n, nil
}

// Close writes the trailer.
func (w *Writer) Close() error {
	if len(w.parts) != len(w.want) {
		return errors.New("backup: the file has fewer parts than its header names")
	}
	all := w.all.Sum(nil)
	if _, err := w.w.Write([]byte(TrailerMagic)); err != nil {
		return err
	}
	// The trailer's own bytes are not part of the file's checksum; the
	// hash is no longer read.
	out := append(append([]byte{}, w.hdrSum...), bytes.Join(w.parts, nil)...)
	_, err := w.w.Write(append(out, all...))
	return err
}

// chunker frames a stream in chunks of at most MaxChunk.
type chunker struct {
	w   *Writer
	sum hash.Hash
	n   int64
}

func (c *chunker) Write(p []byte) (int, error) {
	done := 0
	for len(p) > 0 {
		k := min(len(p), MaxChunk-len(c.w.buf))
		c.w.buf = append(c.w.buf, p[:k]...)
		p, done = p[k:], done+k
		if len(c.w.buf) == MaxChunk {
			if err := c.flush(); err != nil {
				return done, err
			}
		}
	}
	return done, nil
}

func (c *chunker) flush() error {
	if len(c.w.buf) == 0 {
		return nil
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(c.w.buf)))
	if err := c.w.write(n[:], c.w.buf); err != nil {
		return err
	}
	c.sum.Write(c.w.buf)
	c.n += int64(len(c.w.buf))
	c.w.buf = c.w.buf[:0]
	return nil
}

// Reader reads one backup file strictly (D7): every length bounded before
// anything is allocated, the header parsed with unknown fields refused,
// each part's checksum checked before its last chunk is handed on, and the
// trailer checked against everything read.
type Reader struct {
	src     *bufio.Reader
	all     hash.Hash
	trailer bool
	hdr     Header
	hdrSum  [32]byte
	parts   [][32]byte
	cur     *partReader
}

// read fills p, hashing it unless the trailer is being read.
func (r *Reader) read(p []byte, part string) error {
	if _, err := io.ReadFull(r.src, p); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return bad(models.ReasonTruncated, part, "the file ends too early")
		}
		return err
	}
	if !r.trailer {
		r.all.Write(p)
	}
	return nil
}

// ReadHeader reads only the magic line and the header (the list's read).
func ReadHeader(f io.Reader) (Header, error) {
	r, err := NewReader(f)
	if err != nil {
		return Header{}, err
	}
	return r.hdr, nil
}

// NewReader reads and checks the magic line and the header.
func NewReader(f io.Reader) (*Reader, error) {
	r := &Reader{src: bufio.NewReaderSize(f, 64<<10), all: sha256.New()}
	magic := make([]byte, len(Magic))
	if err := r.read(magic, ""); err != nil {
		return nil, err
	}
	if string(magic) != Magic {
		if strings.HasPrefix(string(magic), "skep-backup ") {
			return nil, newerFormat(string(magic))
		}
		return nil, bad(models.ReasonInvalid, "", "this is not a Skep backup file")
	}
	var n [8]byte
	if err := r.read(n[:], ""); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint64(n[:])
	if size == 0 || size > MaxHeader {
		return nil, bad(models.ReasonInvalid, "", "the header's length %d is out of bounds", size)
	}
	raw := make([]byte, size)
	if err := r.read(raw, ""); err != nil {
		return nil, err
	}
	h, err := ParseHeader(raw)
	if err != nil {
		return nil, err
	}
	r.hdr, r.hdrSum = h, sha256.Sum256(raw)
	return r, nil
}

func newerFormat(magic string) error {
	v := strings.TrimSuffix(strings.TrimPrefix(magic, "skep-backup "), "\n")
	if n, err := strconv.Atoi(v); err == nil && n > Format {
		return bad(models.ReasonFormat, "", "this backup's format %d is newer than this build reads (%d)", n, Format)
	}
	return bad(models.ReasonInvalid, "", "this is not a Skep backup file")
}

// ParseHeader parses a header strictly and checks every field (D7).
func ParseHeader(raw []byte) (Header, error) {
	var f struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return Header{}, bad(models.ReasonInvalid, "", "the header is not valid JSON")
	}
	switch {
	case f.Format > Format:
		return Header{}, bad(models.ReasonFormat, "", "this backup's format %d is newer than this build reads (%d)", f.Format, Format)
	case f.Format != Format:
		return Header{}, bad(models.ReasonInvalid, "", "the header's format %d is not one this build knows", f.Format)
	}
	var h Header
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&h); err != nil {
		return Header{}, bad(models.ReasonInvalid, "", "the header does not parse: %v", err)
	}
	if dec.More() {
		return Header{}, bad(models.ReasonInvalid, "", "the header has data after its JSON")
	}
	if err := checkHeader(h); err != nil {
		return Header{}, bad(models.ReasonInvalid, "", "the header is not valid: %v", err)
	}
	return h, nil
}

func checkHeader(h Header) error {
	switch {
	case !hostops.ValidID(h.BackupID) || !hostops.ValidID(h.GuestID) || !hostops.ValidID(h.NodeID):
		return errors.New("an ID does not parse")
	case h.Kind != hostops.OwnerVM && h.Kind != hostops.OwnerContainer:
		return errors.New("kind must be vm or container")
	case !models.ValidGuestName(h.Name):
		return errors.New("the name is not a guest name")
	case h.Created.IsZero() || h.Snapshot != hostops.BackupPrefix+h.BackupID:
		return errors.New("created or snapshot is wrong")
	case len(h.Datasets) == 0 || len(h.Datasets) > hostops.MaxSlot+2 || len(h.NodeName) > 255 || len(h.Version) > 128:
		return errors.New("a list or a text is out of bounds")
	}
	var roles []string
	for i, d := range h.Datasets {
		wantType := "volume"
		if i == 0 {
			wantType = "filesystem"
		}
		if (i == 0) != (d.Role == "root") || !hostops.ValidTreeName(h.Kind, RelOf(d.Role)) || d.Type != wantType ||
			slices.Contains(roles, d.Role) || d.Pool == "" || len(d.Pool) > 255 || strings.ContainsAny(d.Pool, "/@# \t\n") {
			return fmt.Errorf("the dataset %d is not valid", i)
		}
		roles = append(roles, d.Role)
	}
	def, err := replication.ParseDefinition(h.Definition)
	if err != nil {
		return fmt.Errorf("the definition: %w", err)
	}
	var id string
	switch {
	case def.Kind != h.Kind:
		return errors.New("the definition's kind is not the header's")
	case def.VM != nil && h.Kind == hostops.OwnerVM:
		id = def.VM.ID
	case def.Container != nil && h.Kind == hostops.OwnerContainer:
		id = def.Container.ID
	}
	if id != h.GuestID {
		return errors.New("the definition does not describe the header's guest")
	}
	want := []string{"root"}
	if def.VM != nil {
		for _, d := range def.VM.Disks {
			if d.Media == "" {
				want = append(want, "disk"+strconv.Itoa(d.Slot))
			}
		}
	}
	slices.Sort(want)
	slices.Sort(roles)
	if !slices.Equal(want, roles) {
		return errors.New("the datasets are not the definition's disks")
	}
	return nil
}

// Header returns the header.
func (r *Reader) Header() Header { return r.hdr }

// Next opens the next part: its header and a reader of its stream, which
// must be read to its end before Next is called again. After the last part
// it returns io.EOF.
func (r *Reader) Next() (PartHeader, io.Reader, error) {
	if r.cur != nil && !r.cur.done {
		return PartHeader{}, nil, errors.New("backup: the previous part was not read to its end")
	}
	i := len(r.parts)
	if r.cur != nil {
		r.parts = append(r.parts, r.cur.final)
		i++
	}
	r.cur = nil
	if i >= len(r.hdr.Datasets) {
		return PartHeader{}, nil, io.EOF
	}
	want := r.hdr.Datasets[i]
	var n [4]byte
	if err := r.read(n[:], want.Role); err != nil {
		return PartHeader{}, nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > MaxPartHeader {
		return PartHeader{}, nil, bad(models.ReasonInvalid, want.Role, "the part header's length %d is out of bounds", size)
	}
	raw := make([]byte, size)
	if err := r.read(raw, want.Role); err != nil {
		return PartHeader{}, nil, err
	}
	var ph PartHeader
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ph); err != nil || dec.More() || ph.Role != want.Role || ph.Type != want.Type {
		return PartHeader{}, nil, bad(models.ReasonInvalid, want.Role, "the part header is not the header's dataset %d", i)
	}
	r.cur = &partReader{r: r, role: ph.Role, sum: sha256.New(), next: -1}
	return ph, r.cur, nil
}

// Close reads and checks the trailer, and that nothing follows it. Every
// part must have been read.
func (r *Reader) Close() error {
	if _, _, err := r.Next(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("backup: not every part was read")
		}
		return err
	}
	all := r.all.Sum(nil)
	r.trailer = true
	magic := make([]byte, len(TrailerMagic))
	if err := r.read(magic, ""); err != nil {
		return err
	}
	if string(magic) != TrailerMagic {
		return bad(models.ReasonChecksum, "", "the trailer is not where the header's parts end")
	}
	var sum [32]byte
	if err := r.read(sum[:], ""); err != nil {
		return err
	}
	if sum != r.hdrSum {
		return bad(models.ReasonChecksum, "", "the header does not match the trailer's checksum")
	}
	for i, p := range r.parts {
		if err := r.read(sum[:], ""); err != nil {
			return err
		}
		if sum != p {
			return bad(models.ReasonChecksum, r.hdr.Datasets[i].Role, "the part does not match the trailer's checksum")
		}
	}
	if err := r.read(sum[:], ""); err != nil {
		return err
	}
	if !bytes.Equal(sum[:], all) {
		return bad(models.ReasonChecksum, "", "the file does not match the trailer's checksum")
	}
	if _, err := r.src.ReadByte(); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return bad(models.ReasonChecksum, "", "the file has bytes after its trailer")
	}
	return nil
}

// partReader is one part's stream. A chunk is handed on only once the
// length after it has been read; the last chunk only once the part's
// checksum has matched, so a reader that stops at an error never passes on
// a part's last bytes unchecked.
type partReader struct {
	r     *Reader
	role  string
	sum   hash.Hash
	buf   []byte
	next  int64
	done  bool
	final [32]byte
}

func (p *partReader) length() (int64, error) {
	var n [4]byte
	if err := p.r.read(n[:], p.role); err != nil {
		return 0, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > MaxChunk {
		return 0, bad(models.ReasonInvalid, p.role, "a chunk's length %d is out of bounds", size)
	}
	return int64(size), nil
}

// end reads and checks the part's checksum.
func (p *partReader) end() error {
	var sum [32]byte
	if err := p.r.read(sum[:], p.role); err != nil {
		return err
	}
	if !bytes.Equal(sum[:], p.sum.Sum(nil)) {
		return bad(models.ReasonChecksum, p.role, "the stream does not match its checksum")
	}
	p.final, p.done = sum, true
	return nil
}

func (p *partReader) Read(b []byte) (int, error) {
	if len(p.buf) == 0 {
		if p.done {
			return 0, io.EOF
		}
		size := p.next
		p.next = -1
		if size < 0 {
			var err error
			if size, err = p.length(); err != nil {
				return 0, err
			}
		}
		if size == 0 {
			if err := p.end(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		p.buf = make([]byte, size)
		if err := p.r.read(p.buf, p.role); err != nil {
			return 0, err
		}
		p.sum.Write(p.buf)
		next, err := p.length()
		if err != nil {
			return 0, err
		}
		p.next = next
		if next == 0 {
			if err := p.end(); err != nil {
				return 0, err
			}
		}
	}
	n := copy(b, p.buf)
	p.buf = p.buf[n:]
	return n, nil
}
