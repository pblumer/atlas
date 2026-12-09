package query

import (
	"context"
	"strings"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/objectauth"
)

// Search limits (ADR-0589 §7).
const (
	DefaultSearchLimit = 20
	MaxSearchLimit     = 100
	// SearchBatch is how many candidates one authorization batch decides.
	SearchBatch = 64
)

// Hit is one search result.
type Hit struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}

// Search finds nodes by a token prefix of their name or identity, or by a prefix of
// their canonical id when q has a colon. kind, when not empty, keeps one node kind.
// Candidates are decided in batches of SearchBatch until limit visible hits are
// found. Hidden hits are neither returned nor counted. A limit of zero means
// DefaultSearchLimit, and one above MaxSearchLimit is lowered to it.
func (e *Engine) Search(ctx context.Context, pin *index.Pin, who *httpapi.Principal, q, kind string, limit int) ([]Hit, error) {
	q = strings.TrimSpace(q)
	switch {
	case q == "":
		return nil, invalid("a search needs a query")
	case limit < 0:
		return nil, invalid("limit is negative")
	case limit == 0:
		limit = DefaultSearchLimit
	case limit > MaxSearchLimit:
		limit = MaxSearchLimit
	}
	if kind != "" {
		if _, ok := graphmodel.KindOf(kind); !ok {
			return nil, invalid("kind %q is not declared", kind)
		}
	}
	out := []Hit{}
	var refs []index.Ref
	var objs []objectauth.Object
	var err error
	flush := func() bool {
		dec := make([]objectauth.Decision, len(objs))
		if cerr := objectauth.Check(ctx, e.az, who, objectauth.See, objs, dec); cerr != nil {
			err = cerr
			return false
		}
		for i, r := range refs {
			if dec[i].Allowed() && len(out) < limit {
				id, state := pin.Node(r)
				out = append(out, Hit{ID: id.String(), Kind: id.Kind(), State: state.String()})
			}
		}
		refs, objs = refs[:0], objs[:0]
		return len(out) < limit
	}
	pin.Search(q, func(r index.Ref) bool {
		id, _ := pin.Node(r)
		if kind != "" && id.Kind() != kind {
			return true
		}
		refs = append(refs, r)
		objs = append(objs, object(id))
		return len(refs) < SearchBatch || flush()
	})
	if err == nil && len(refs) > 0 {
		flush()
	}
	if err != nil {
		return nil, wrapAuth(err)
	}
	return out, nil
}
