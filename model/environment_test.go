package model

import (
	"reflect"
	"testing"
)

// TestEnvironmentValuesRoundTrip keeps the two values of
// ADR-draft-environment-values-conditional-start decodable from what they encode,
// and refuses a buffer cut short instead of reading past it.
func TestEnvironmentValuesRoundTrip(t *testing.T) {
	for _, want := range []Value{
		&EnvironmentValue{Name: "bestand", Kind: VarNumber, Text: "15", Actor: "user:1", At: 1700000000000000000},
		&EnvironmentValue{Name: "offen", Kind: VarBool, Bool: true},
		&EnvironmentValue{Name: "lager", Kind: VarJSON, Text: `{"a":1}`, Actor: "token:x", At: 3},
		&ConditionalStartValue{ProcessId: "nachbestellen", ElementId: "low", ProcessDefKey: 42, InstanceKey: 7, Started: true},
		&ConditionalStartValue{ProcessId: "p", ElementId: "s", Error: "boom"},
	} {
		raw := AppendValue(nil, want)
		got, err := DecodeValue(want.ValueType(), raw)
		if err != nil {
			t.Fatalf("%T: decode: %v", want, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%T: round trip = %+v, want %+v", want, got, want)
		}
		for n := 0; n < len(raw); n++ {
			if _, err := DecodeValue(want.ValueType(), raw[:n]); err == nil {
				t.Errorf("%T: a buffer of %d of %d bytes decoded without an error", want, n, len(raw))
				break
			}
		}
	}
}
