package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// Environment values (ADR-draft-environment-values-conditional-start).
//
// Named values the installation holds about its environment, set by an external system
// or a person and read by a conditional start event as environment.NAME. A change of one
// evaluates the conditional starts in the batch of the change, and a condition that has
// become true starts its process there. The values and the latches are engine facts;
// these handlers only hand the change to the processor and read the state back.

const (
	// maxEnvironmentValueBytes bounds one value as JSON text.
	maxEnvironmentValueBytes = 16 << 10
	// maxEnvironmentValues bounds how many values the installation holds.
	maxEnvironmentValues = 1000
)

var environmentNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// validEnvironmentName reports whether a name can be an environment value's: letters,
// digits and underscores, starting with a letter, at most 64 characters — a name FEEL
// reads as environment.NAME without quoting.
func validEnvironmentName(name string) bool { return environmentNameRE.MatchString(name) }

type environmentValueView struct {
	Name      string          `json:"name"`
	Value     json.RawMessage `json:"value"`
	SetBy     string          `json:"setBy,omitempty"`
	SetByName string          `json:"setByName,omitempty"`
	SetAt     int64           `json:"setAt"` // unix milliseconds
}

type conditionalStartView struct {
	ProcessID   string   `json:"processId"`
	ProcessName string   `json:"processName,omitempty"`
	Version     int32    `json:"version"`
	DefKey      uint64   `json:"definitionKey"`
	ElementID   string   `json:"elementId"`
	Condition   string   `json:"condition"`
	Reads       []string `json:"reads"`
	ReadsAll    bool     `json:"readsAll,omitempty"`
	Active      bool     `json:"active"`
	// Met is whether the condition was true when last evaluated; Decided is false for a
	// start event nothing has evaluated yet, which counts as not met.
	Met         bool   `json:"met"`
	Decided     bool   `json:"decided"`
	InstanceKey uint64 `json:"lastInstanceKey,omitempty"`
	Error       string `json:"error,omitempty"`
}

type environmentValuesResp struct {
	Values []environmentValueView `json:"values"`
	Starts []conditionalStartView `json:"starts"`
}

type environmentChangeResp struct {
	Name    string                    `json:"name"`
	Changed bool                      `json:"changed"`
	Started []environmentStartedEntry `json:"started"`
}

type environmentStartedEntry struct {
	ProcessID   string `json:"processId"`
	ElementID   string `json:"elementId"`
	DefKey      uint64 `json:"definitionKey"`
	InstanceKey uint64 `json:"instanceKey"`
}

// handleGetEnvironmentValues lists the values the installation holds and every
// conditional start event of the newest version of each process: what it reads and
// whether its condition is met.
func (s *Server) handleGetEnvironmentValues(w http.ResponseWriter, r *http.Request) {
	out := environmentValuesResp{Values: []environmentValueView{}, Starts: []conditionalStartView{}}
	var readErr error
	s.do(func() {
		readErr = s.store.EnvironmentValues(func(v *model.EnvironmentValue) error {
			out.Values = append(out.Values, environmentValueView{
				Name: v.Name, Value: environmentJSON(v), SetBy: v.Actor, SetAt: v.At / int64(time.Millisecond),
			})
			return nil
		})
		if readErr != nil {
			return
		}
		latches := map[string]state.ConditionalStartLatch{}
		if readErr = s.store.ConditionalStarts(func(l *state.ConditionalStartLatch) error {
			latches[l.ProcessId+"\x00"+l.ElementId] = *l
			return nil
		}); readErr != nil {
			return
		}
		seen := map[string]bool{}
		for _, key := range s.order {
			d := s.deployments[key]
			if d == nil || d.cp == nil || seen[d.ProcessID] || !d.cp.HasConditionalStarts() {
				continue
			}
			seen[d.ProcessID] = true
			latest := s.latestDeploymentOf(d.ProcessID)
			if latest == nil || latest.cp == nil {
				continue
			}
			cp := latest.cp
			for _, id := range cp.ConditionalStartEvents() {
				det := cp.ConditionalStart(cp.Node(id).Detail)
				el := cp.ElementBpmnId(id)
				v := conditionalStartView{
					ProcessID: latest.ProcessID, ProcessName: latest.Name, Version: latest.Version,
					DefKey: latest.Key, ElementID: el,
					Reads: append([]string{}, det.Members...), ReadsAll: det.ReadsAll,
					Active: !latest.inactive,
				}
				if det.Condition != nil {
					v.Condition = det.Condition.Source()
				}
				if l, ok := latches[latest.ProcessID+"\x00"+el]; ok {
					v.Decided, v.Met, v.InstanceKey, v.Error = true, l.Met, l.InstanceKey, l.Error
				}
				out.Starts = append(out.Starts, v)
			}
		}
	})
	if readErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read environment values: "+readErr.Error())
		return
	}
	namer := s.principalNamer()
	for i := range out.Values {
		out.Values[i].SetByName = namer(out.Values[i].SetBy)
	}
	sort.Slice(out.Starts, func(i, j int) bool {
		if out.Starts[i].ProcessID != out.Starts[j].ProcessID {
			return out.Starts[i].ProcessID < out.Starts[j].ProcessID
		}
		return out.Starts[i].ElementID < out.Starts[j].ElementID
	})
	httpapi.JSON(w, http.StatusOK, out)
}

// handlePutEnvironmentValue sets one value. Body: {"value": <JSON>}. A value equal to the
// one held changes nothing and starts nothing.
func (s *Server) handlePutEnvironmentValue(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validEnvironmentName(name) {
		httpapi.Error(w, http.StatusBadRequest, "an environment value's name is letters, digits and underscores, starting with a letter, at most 64 characters: "+name)
		return
	}
	body, err := io.ReadAll(httpapi.LimitBody(w, r, s.budgets().Request))
	if err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	kind, b, text, msg := environmentValueOf(payload.Value)
	if msg != "" {
		httpapi.Error(w, http.StatusBadRequest, msg)
		return
	}
	var (
		res     engine.EnvironmentResult
		full    bool
		readErr error
	)
	s.do(func() {
		count, held := 0, false
		if readErr = s.store.EnvironmentValues(func(v *model.EnvironmentValue) error {
			count++
			held = held || v.Name == name
			return nil
		}); readErr != nil {
			return
		}
		if !held && count >= maxEnvironmentValues {
			full = true
			return
		}
		s.proc.SetEnvironmentValue(name, kind, b, text, environmentActor(r), &res)
	})
	switch {
	case readErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read environment values: "+readErr.Error())
		return
	case full:
		httpapi.Error(w, http.StatusConflict, "this installation holds "+strconv.Itoa(maxEnvironmentValues)+" environment values already; remove one first")
		return
	}
	s.answerEnvironmentChange(w, name, &res)
}

// handleDeleteEnvironmentValue removes one value. Removing a value that is not held is
// answered as unchanged, not as an error: the state asked for is the state there is.
func (s *Server) handleDeleteEnvironmentValue(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validEnvironmentName(name) {
		httpapi.Error(w, http.StatusBadRequest, "not an environment value's name: "+name)
		return
	}
	var res engine.EnvironmentResult
	s.do(func() { s.proc.RemoveEnvironmentValue(name, environmentActor(r), &res) })
	s.answerEnvironmentChange(w, name, &res)
}

func (s *Server) answerEnvironmentChange(w http.ResponseWriter, name string, res *engine.EnvironmentResult) {
	if err := s.drive(); err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "environment value: "+err.Error())
		return
	}
	out := environmentChangeResp{Name: name, Changed: res.Changed, Started: []environmentStartedEntry{}}
	for _, st := range res.Started {
		out.Started = append(out.Started, environmentStartedEntry{
			ProcessID: st.ProcessId, ElementID: st.ElementId, DefKey: st.DefKey, InstanceKey: st.InstanceKey,
		})
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// environmentActor is who changed a value, as a principal reference: the account id,
// which the Console resolves to a name, rather than the name itself, so the log does
// not carry it.
func environmentActor(r *http.Request) string {
	if p := httpapi.PrincipalFrom(r.Context()); p != nil {
		return p.UserID
	}
	return ""
}

// environmentValueOf checks a value and turns it into the form a variable is stored in.
// The message is non-empty when the value is refused.
func environmentValueOf(raw json.RawMessage) (model.VarKind, bool, string, string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false, "", `a value is required ({"value": …}); to remove an environment value, DELETE it`
	}
	if len(raw) > maxEnvironmentValueBytes {
		return 0, false, "", "an environment value is at most 16 KiB as JSON"
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, false, "", "invalid value: " + err.Error()
	}
	switch x := v.(type) {
	case bool:
		return model.VarBool, x, "", ""
	case json.Number:
		n := expr.FromJSON(x)
		_, _, text := expr.Classify(n)
		if text == "" {
			return 0, false, "", "not a number FEEL can read: " + x.String()
		}
		return model.VarNumber, false, text, ""
	case string:
		return model.VarString, false, x, ""
	case map[string]any, []any:
		text, ok := expr.ToJSON(expr.FromJSON(x))
		if !ok {
			return 0, false, "", "the value is not encodable as JSON"
		}
		return model.VarJSON, false, text, ""
	}
	return 0, false, "", "unsupported value"
}

// environmentJSON renders a held value back as JSON.
func environmentJSON(v *model.EnvironmentValue) json.RawMessage {
	switch v.Kind {
	case model.VarBool:
		if v.Bool {
			return json.RawMessage("true")
		}
		return json.RawMessage("false")
	case model.VarNumber, model.VarJSON:
		return json.RawMessage(v.Text)
	case model.VarString:
		b, _ := json.Marshal(v.Text)
		return b
	}
	return json.RawMessage("null")
}
