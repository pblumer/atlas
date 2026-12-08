package store

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
)

// Segment is layout (b): one append-only journal file of framed records
// (uvarint length, CRC32C, payload) and in-memory indexes rebuilt on open.
// Records are kept in memory with interned strings.
type Segment struct {
	f   *os.File
	buf []byte

	recs         []Assertion
	byID         map[ID]int32
	bySubject    map[string][]int32
	byPredObj    map[[2]string][]int32
	bySubjPred   map[[2]string][]int32
	supersededBy map[ID]ID
	strs         map[string]string
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// OpenSegment opens (and replays) the journal in dir.
func OpenSegment(dir string) (*Segment, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "journal.seg"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	s := &Segment{
		f: f, byID: map[ID]int32{}, bySubject: map[string][]int32{},
		byPredObj: map[[2]string][]int32{}, bySubjPred: map[[2]string][]int32{},
		supersededBy: map[ID]ID{}, strs: map[string]string{},
	}
	if err := s.replay(); err != nil {
		f.Close()
		return nil, err
	}
	return s, nil
}

func (s *Segment) intern(b []byte) string {
	if v, ok := s.strs[string(b)]; ok {
		return v
	}
	v := string(b)
	s.strs[v] = v
	return v
}

// replay reads every frame; a torn tail (short or bad-CRC last frame) is
// truncated, as an un-fsynced append never became visible.
func (s *Segment) replay() error {
	if _, err := s.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(s.f, 1<<20)
	var off int64
	var payload []byte
	for {
		n, err := binary.ReadUvarint(r)
		if err != nil {
			break
		}
		var crc [4]byte
		if _, err := io.ReadFull(r, crc[:]); err != nil {
			break
		}
		if cap(payload) < int(n) {
			payload = make([]byte, n)
		}
		payload = payload[:n]
		if _, err := io.ReadFull(r, payload); err != nil {
			break
		}
		if crc32.Checksum(payload, castagnoli) != binary.LittleEndian.Uint32(crc[:]) {
			break
		}
		a, err := decode(payload, s.intern)
		if err != nil {
			return err
		}
		s.index(a)
		off += int64(uvarintLen(n)) + 4 + int64(n)
	}
	if err := s.f.Truncate(off); err != nil {
		return err
	}
	_, err := s.f.Seek(off, io.SeekStart)
	return err
}

func uvarintLen(v uint64) int {
	var b [binary.MaxVarintLen64]byte
	return binary.PutUvarint(b[:], v)
}

func (s *Segment) index(a Assertion) {
	i := int32(len(s.recs))
	s.recs = append(s.recs, a)
	s.byID[a.ID] = i
	s.bySubject[a.Subject] = append(s.bySubject[a.Subject], i)
	if !a.Literal {
		k := [2]string{a.Predicate, a.Object}
		s.byPredObj[k] = append(s.byPredObj[k], i)
	}
	sp := [2]string{a.Subject, a.Predicate}
	s.bySubjPred[sp] = append(s.bySubjPred[sp], i)
	if a.Supersedes != (ID{}) {
		s.supersededBy[a.Supersedes] = a.ID
	}
}

// Append writes the batch, fsyncs, then indexes it (durable before visible).
func (s *Segment) Append(batch []Assertion) error {
	s.buf = s.buf[:0]
	var p []byte
	for i := range batch {
		p = encode(p[:0], &batch[i])
		s.buf = binary.AppendUvarint(s.buf, uint64(len(p)))
		s.buf = binary.LittleEndian.AppendUint32(s.buf, crc32.Checksum(p, castagnoli))
		s.buf = append(s.buf, p...)
	}
	if _, err := s.f.Write(s.buf); err != nil {
		return err
	}
	if err := s.f.Sync(); err != nil {
		return err
	}
	for _, a := range batch {
		a.Subject, a.Predicate, a.Object, a.By = s.intern([]byte(a.Subject)), s.intern([]byte(a.Predicate)), s.intern([]byte(a.Object)), s.intern([]byte(a.By))
		s.index(a)
	}
	return nil
}

func (s *Segment) Get(id ID) (Assertion, bool, error) {
	i, ok := s.byID[id]
	if !ok {
		return Assertion{}, false, nil
	}
	return s.recs[i], true, nil
}

func (s *Segment) ids(is []int32) []ID {
	out := make([]ID, len(is))
	for j, i := range is {
		out[j] = s.recs[i].ID
	}
	return out
}

func (s *Segment) BySubject(subject string) ([]ID, error) { return s.ids(s.bySubject[subject]), nil }

func (s *Segment) ByPredicateObject(pred, obj string) ([]ID, error) {
	return s.ids(s.byPredObj[[2]string{pred, obj}]), nil
}

func (s *Segment) AsOf(subject, pred string, t int64) (Assertion, bool, error) {
	cands := s.bySubjPred[[2]string{subject, pred}]
	for j := len(cands) - 1; j >= 0; j-- {
		a := s.recs[cands[j]]
		if _, gone := s.supersededBy[a.ID]; gone {
			continue
		}
		if a.ValidFrom <= t && t < a.ValidTo {
			return a, true, nil
		}
	}
	return Assertion{}, false, nil
}

func (s *Segment) Chain(id ID) ([]ID, error) {
	var out []ID
	for id != (ID{}) {
		i, ok := s.byID[id]
		if !ok {
			return out, errors.New("store: broken chain")
		}
		out = append(out, id)
		id = s.recs[i].Supersedes
	}
	return out, nil
}

func (s *Segment) Close() error { return s.f.Close() }
