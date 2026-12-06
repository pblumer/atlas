package model

import "encoding/binary"

// EnvironmentValue is one value the installation holds about its environment: a stock
// level, a temperature, a state some external system reports
// (ADR-draft-environment-values-conditional-start). A conditional start event reads the
// values under the namespace environment; a change of one is what makes the engine
// evaluate those conditions again.
//
// It is an engine fact rather than a sidecar record because the evaluation it causes,
// the latch it moves and the instance it creates are engine facts written in the same
// batch: the cause belongs in the log beside its consequence.
//
// On IntentEnvironmentValueSet every field is meaningful; on
// IntentEnvironmentValueRemoved only Name, Actor and At. At is the command's time,
// frozen into the event (invariant I6). Actor is a principal reference, as a variable
// override's is (ADR-0098).
type EnvironmentValue struct {
	Name  string
	Kind  VarKind
	Bool  bool
	Text  string
	Actor string
	At    int64 // Unix nanoseconds
}

func (*EnvironmentValue) ValueType() ValueType { return VTEnvironmentValue }

func (v *EnvironmentValue) encode(dst []byte) []byte {
	dst = append(dst, byte(v.Kind), boolByte(v.Bool))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.At))
	dst = appendString(dst, v.Name)
	dst = appendString(dst, v.Text)
	return appendString(dst, v.Actor)
}

func (v *EnvironmentValue) decode(src []byte) error {
	if len(src) < 10 {
		return ErrShortBuffer
	}
	v.Kind, v.Bool = VarKind(src[0]), src[1] != 0
	v.At = int64(binary.LittleEndian.Uint64(src[2:]))
	name, rest, err := readString(src[10:])
	if err != nil {
		return err
	}
	text, rest, err := readString(rest)
	if err != nil {
		return err
	}
	actor, _, err := readString(rest)
	if err != nil {
		return err
	}
	v.Name, v.Text, v.Actor = name, text, actor
	return nil
}

// ConditionalStartValue is the latch of one conditional start event: whether its
// condition is met (ADR-draft-environment-values-conditional-start). The clause has
// the condition "become false and then true before the Event can be triggered again",
// which is a fact about the past; this is where it is kept.
//
// It is keyed by the process id and the BPMN id of the start event, not by a
// definition key, so a new version of the process inherits the latch of the old one.
//
// IntentConditionalStartMet: the condition became true. Started says whether an
// instance was created in the same batch — not when the latch was brought in line
// after a deploy, nor when the definition is deactivated (ADR-0119) — and InstanceKey
// names it.
// IntentConditionalStartUnmet: the condition is not true (any more), or the start event
// is gone. Error is what the evaluation failed with, if it failed.
type ConditionalStartValue struct {
	ProcessId     string
	ElementId     string
	ProcessDefKey uint64
	InstanceKey   uint64
	Started       bool
	Error         string
}

func (*ConditionalStartValue) ValueType() ValueType { return VTConditionalStart }

func (v *ConditionalStartValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.InstanceKey)
	dst = append(dst, boolByte(v.Started))
	dst = appendString(dst, v.ProcessId)
	dst = appendString(dst, v.ElementId)
	return appendString(dst, v.Error)
}

func (v *ConditionalStartValue) decode(src []byte) error {
	if len(src) < 17 {
		return ErrShortBuffer
	}
	v.ProcessDefKey = binary.LittleEndian.Uint64(src)
	v.InstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.Started = src[16] != 0
	pid, rest, err := readString(src[17:])
	if err != nil {
		return err
	}
	eid, rest, err := readString(rest)
	if err != nil {
		return err
	}
	msg, _, err := readString(rest)
	if err != nil {
		return err
	}
	v.ProcessId, v.ElementId, v.Error = pid, eid, msg
	return nil
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}
