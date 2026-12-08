package store

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

// Pebble is layout (a): the records and every secondary index as keys in one
// Pebble instance of the store's own (its WAL is the store's journal, not the
// engine's). Key families, separated by 0x00:
//
//	a <id>                       -> record
//	s <subject> <id>             -> -
//	o <predicate> <object> <id>  -> -
//	v <subject> <predicate> <id> -> validFrom, validTo (16 bytes)
//	x <id>                       -> superseding id
type Pebble struct {
	db    *pebble.DB
	cache *pebble.Cache
	buf   []byte
}

// OpenPebble opens the store in dir with a block cache of cacheBytes.
func OpenPebble(dir string, cacheBytes int64) (*Pebble, error) {
	c := pebble.NewCache(cacheBytes)
	db, err := pebble.Open(dir, &pebble.Options{Cache: c})
	if err != nil {
		c.Unref()
		return nil, err
	}
	return &Pebble{db: db, cache: c}, nil
}

func key(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p) + 1
	}
	k := make([]byte, 0, n)
	for i, p := range parts {
		if i > 0 {
			k = append(k, 0)
		}
		k = append(k, p...)
	}
	return k
}

func (p *Pebble) Append(batch []Assertion) error {
	b := p.db.NewBatch()
	defer b.Close()
	for i := range batch {
		a := &batch[i]
		p.buf = encode(p.buf[:0], a)
		if err := b.Set(key([]byte("a"), a.ID[:]), p.buf, nil); err != nil {
			return err
		}
		_ = b.Set(key([]byte("s"), []byte(a.Subject), a.ID[:]), nil, nil)
		if !a.Literal {
			_ = b.Set(key([]byte("o"), []byte(a.Predicate), []byte(a.Object), a.ID[:]), nil, nil)
		}
		var vt [16]byte
		binary.BigEndian.PutUint64(vt[:8], uint64(a.ValidFrom))
		binary.BigEndian.PutUint64(vt[8:], uint64(a.ValidTo))
		_ = b.Set(key([]byte("v"), []byte(a.Subject), []byte(a.Predicate), a.ID[:]), vt[:], nil)
		if a.Supersedes != (ID{}) {
			_ = b.Set(key([]byte("x"), a.Supersedes[:]), a.ID[:], nil)
		}
	}
	return b.Commit(pebble.Sync)
}

func (p *Pebble) Get(id ID) (Assertion, bool, error) {
	v, c, err := p.db.Get(key([]byte("a"), id[:]))
	if errors.Is(err, pebble.ErrNotFound) {
		return Assertion{}, false, nil
	}
	if err != nil {
		return Assertion{}, false, err
	}
	defer c.Close()
	a, err := decode(v, nil)
	return a, err == nil, err
}

func upper(prefix []byte) []byte {
	u := append([]byte(nil), prefix...)
	return append(u, 0xff)
}

// scanIDs returns the trailing 16-byte id of every key under prefix.
func (p *Pebble) scanIDs(prefix []byte) ([]ID, error) {
	it, err := p.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: upper(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []ID
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		var id ID
		copy(id[:], k[len(k)-16:])
		out = append(out, id)
	}
	return out, it.Error()
}

func (p *Pebble) BySubject(subject string) ([]ID, error) {
	return p.scanIDs(key([]byte("s"), []byte(subject), nil))
}

func (p *Pebble) ByPredicateObject(pred, obj string) ([]ID, error) {
	return p.scanIDs(key([]byte("o"), []byte(pred), []byte(obj), nil))
}

func (p *Pebble) superseded(id ID) (bool, error) {
	_, c, err := p.db.Get(key([]byte("x"), id[:]))
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.Close()
	return true, nil
}

func (p *Pebble) AsOf(subject, pred string, t int64) (Assertion, bool, error) {
	prefix := key([]byte("v"), []byte(subject), []byte(pred), nil)
	it, err := p.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: upper(prefix)})
	if err != nil {
		return Assertion{}, false, err
	}
	defer it.Close()
	for it.Last(); it.Valid(); it.Prev() {
		v := it.Value()
		from, to := int64(binary.BigEndian.Uint64(v[:8])), int64(binary.BigEndian.Uint64(v[8:]))
		if from > t || t >= to {
			continue
		}
		k := it.Key()
		var id ID
		copy(id[:], k[len(k)-16:])
		if gone, err := p.superseded(id); err != nil || gone {
			if err != nil {
				return Assertion{}, false, err
			}
			continue
		}
		return p.Get(id)
	}
	return Assertion{}, false, it.Error()
}

func (p *Pebble) Chain(id ID) ([]ID, error) {
	var out []ID
	for id != (ID{}) {
		a, ok, err := p.Get(id)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, errors.New("store: broken chain")
		}
		out = append(out, id)
		id = a.Supersedes
	}
	return out, nil
}

// DiskBytes reports Pebble's on-disk size.
func (p *Pebble) DiskBytes() uint64 { return p.db.Metrics().DiskSpaceUsage() }

func (p *Pebble) Close() error {
	err := p.db.Close()
	p.cache.Unref()
	return err
}
