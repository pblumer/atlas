package state

import (
	"bytes"
	"fmt"

	"github.com/cockroachdb/pebble"

	"github.com/pblumer/atlas/model"
)

// Environment values and the latches of conditional start events
// (ADR-draft-environment-values-conditional-start).
//
// Both are installation-wide, not keyed under an instance, and both are small: a few
// values that external systems report, one latch per conditional start event. The
// command path reads them through the transaction, so a value or a latch written
// earlier in the same batch counts.

func keyEnvironmentValue(name string) []byte {
	return append([]byte{byte(cfEnvironmentValue)}, name...)
}

// keyConditionalStart keys a latch by the process id and the start event's BPMN id. The
// 0x00 separator keeps a process id that prefixes another from reading its latches.
func keyConditionalStart(processID, elementID string) []byte {
	out := make([]byte, 0, 2+len(processID)+len(elementID))
	out = append(out, byte(cfConditionalStart))
	out = append(out, processID...)
	out = append(out, 0x00)
	return append(out, elementID...)
}

// PutEnvironmentValue records the value a name holds.
func (t *Tx) PutEnvironmentValue(v *model.EnvironmentValue) error {
	t.scratch = model.AppendValue(t.scratch[:0], v)
	return t.b.Set(keyEnvironmentValue(v.Name), t.scratch, nil)
}

// DeleteEnvironmentValue drops a name's value. Dropping one that is not held is no
// error.
func (t *Tx) DeleteEnvironmentValue(name string) error {
	return t.b.Delete(keyEnvironmentValue(name), nil)
}

// EnvironmentValue returns the value a name holds, through the transaction.
func (t *Tx) EnvironmentValue(name string) (model.EnvironmentValue, bool, error) {
	var v model.EnvironmentValue
	raw, ok, err := getCopy(t.b, keyEnvironmentValue(name))
	if err != nil || !ok {
		return v, false, err
	}
	if err := model.DecodeValueInto(&v, raw); err != nil {
		return v, false, fmt.Errorf("state: environment value %q: %w", name, err)
	}
	return v, true, nil
}

// EnvironmentValues calls fn for every value held, by name, through the transaction.
func (t *Tx) EnvironmentValues(fn func(v *model.EnvironmentValue) error) error {
	return eachEnvironmentValue(t.b, fn)
}

// EnvironmentValues calls fn for every value held, by name.
func (q queries) EnvironmentValues(fn func(v *model.EnvironmentValue) error) error {
	return eachEnvironmentValue(q.r, fn)
}

func eachEnvironmentValue(r iterReader, fn func(v *model.EnvironmentValue) error) error {
	prefix := []byte{byte(cfEnvironmentValue)}
	return scanRangeWith(r, prefix, prefixEnd(prefix), func(_, raw []byte) error {
		var v model.EnvironmentValue
		if err := model.DecodeValueInto(&v, raw); err != nil {
			return fmt.Errorf("state: environment value: %w", err)
		}
		return fn(&v)
	})
}

// ConditionalStartLatch is what the state holds about one conditional start event: the
// fact last written about it and whether its condition is met.
type ConditionalStartLatch struct {
	Met bool
	model.ConditionalStartValue
}

// PutConditionalStart records a latch: met after IntentConditionalStartMet, not met
// after IntentConditionalStartUnmet.
func (t *Tx) PutConditionalStart(v *model.ConditionalStartValue, met bool) error {
	t.scratch = append(t.scratch[:0], boolByte(met))
	t.scratch = model.AppendValue(t.scratch, v)
	return t.b.Set(keyConditionalStart(v.ProcessId, v.ElementId), t.scratch, nil)
}

// DeleteConditionalStart drops a latch (IntentConditionalStartCleared).
func (t *Tx) DeleteConditionalStart(processID, elementID string) error {
	return t.b.Delete(keyConditionalStart(processID, elementID), nil)
}

// ConditionalStart returns a latch through the transaction; ok is false for a start
// event no evaluation has decided about, which counts as not met.
func (t *Tx) ConditionalStart(processID, elementID string) (ConditionalStartLatch, bool, error) {
	raw, ok, err := getCopy(t.b, keyConditionalStart(processID, elementID))
	if err != nil || !ok {
		return ConditionalStartLatch{}, false, err
	}
	l, err := decodeLatch(raw)
	return l, err == nil, err
}

// ConditionalStartsOf calls fn for every latch of a process, through the transaction.
func (t *Tx) ConditionalStartsOf(processID string, fn func(l *ConditionalStartLatch) error) error {
	prefix := append(append([]byte{byte(cfConditionalStart)}, processID...), 0x00)
	return eachLatch(t.b, prefix, fn)
}

// ConditionalStarts calls fn for every latch held.
func (q queries) ConditionalStarts(fn func(l *ConditionalStartLatch) error) error {
	return eachLatch(q.r, []byte{byte(cfConditionalStart)}, fn)
}

func eachLatch(r iterReader, prefix []byte, fn func(l *ConditionalStartLatch) error) error {
	return scanRangeWith(r, prefix, prefixEnd(prefix), func(_, raw []byte) error {
		l, err := decodeLatch(raw)
		if err != nil {
			return err
		}
		return fn(&l)
	})
}

func decodeLatch(raw []byte) (ConditionalStartLatch, error) {
	var l ConditionalStartLatch
	if len(raw) < 1 {
		return l, fmt.Errorf("state: conditional start latch is empty")
	}
	l.Met = raw[0] != 0
	if err := model.DecodeValueInto(&l.ConditionalStartValue, bytes.Clone(raw[1:])); err != nil {
		return l, fmt.Errorf("state: conditional start latch: %w", err)
	}
	return l, nil
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

var _ iterReader = (*pebble.Batch)(nil)
