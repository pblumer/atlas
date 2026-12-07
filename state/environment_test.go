package state_test

import (
	"testing"

	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// Environment values are kept by name, read back through the transaction that wrote
// them and through the store, and dropped on removal; removing a name not held is no
// error (ADR-draft-environment-values-conditional-start).
func TestEnvironmentValuesAreKeptByName(t *testing.T) {
	s := openStore(t)
	commit(t, s, func(tx *state.Tx) error {
		for _, v := range []model.EnvironmentValue{
			{Name: "stock", Kind: model.VarNumber, Text: "12", Actor: "u1", At: 100},
			{Name: "open", Kind: model.VarBool, Bool: true, At: 110},
			{Name: "mode", Kind: model.VarString, Text: "eco", At: 120},
		} {
			v := v
			if err := tx.PutEnvironmentValue(&v); err != nil {
				return err
			}
		}
		// The batch reads what it wrote.
		v, ok, err := tx.EnvironmentValue("stock")
		if err != nil || !ok || v.Text != "12" || v.Actor != "u1" || v.At != 100 {
			t.Errorf("stock in the batch = %+v %v %v, want 12 set by u1 at 100", v, ok, err)
		}
		var n int
		if err := tx.EnvironmentValues(func(*model.EnvironmentValue) error { n++; return nil }); err != nil || n != 3 {
			t.Errorf("values in the batch = %d %v, want 3", n, err)
		}
		if _, ok, err := tx.EnvironmentValue("absent"); ok || err != nil {
			t.Errorf("an absent name = %v %v, want not held", ok, err)
		}
		return nil
	})

	var names []string
	if err := s.EnvironmentValues(func(v *model.EnvironmentValue) error {
		names = append(names, v.Name)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(names) != 3 || names[0] != "mode" || names[1] != "open" || names[2] != "stock" {
		t.Fatalf("names = %v, want mode, open, stock in name order", names)
	}

	commit(t, s, func(tx *state.Tx) error {
		if err := tx.DeleteEnvironmentValue("absent"); err != nil {
			return err
		}
		return tx.DeleteEnvironmentValue("stock")
	})
	commit(t, s, func(tx *state.Tx) error {
		if _, ok, err := tx.EnvironmentValue("stock"); ok || err != nil {
			t.Errorf("stock after removal = %v %v, want not held", ok, err)
		}
		return nil
	})
}

// A latch is keyed by process id and start event: a process id that prefixes another
// does not read the other's latches, and a cleared latch is gone.
func TestConditionalStartLatchesAreKeyedByProcessAndElement(t *testing.T) {
	s := openStore(t)
	commit(t, s, func(tx *state.Tx) error {
		if err := tx.PutConditionalStart(&model.ConditionalStartValue{ProcessId: "restock", ElementId: "low", ProcessDefKey: 7, InstanceKey: 42, Started: true}, true); err != nil {
			return err
		}
		if err := tx.PutConditionalStart(&model.ConditionalStartValue{ProcessId: "restock", ElementId: "empty", ProcessDefKey: 7, Error: "boom"}, false); err != nil {
			return err
		}
		if err := tx.PutConditionalStart(&model.ConditionalStartValue{ProcessId: "restock-eu", ElementId: "low", ProcessDefKey: 9}, true); err != nil {
			return err
		}
		l, ok, err := tx.ConditionalStart("restock", "low")
		if err != nil || !ok || !l.Met || l.InstanceKey != 42 || !l.Started || l.ProcessDefKey != 7 {
			t.Errorf("restock/low = %+v %v %v, want met, started instance 42 of definition 7", l, ok, err)
		}
		if _, ok, err := tx.ConditionalStart("restock", "never"); ok || err != nil {
			t.Errorf("an undecided start = %v %v, want not held", ok, err)
		}
		var own []string
		if err := tx.ConditionalStartsOf("restock", func(l *state.ConditionalStartLatch) error {
			own = append(own, l.ElementId)
			return nil
		}); err != nil {
			return err
		}
		if len(own) != 2 {
			t.Errorf("latches of restock = %v, want empty and low, not restock-eu's", own)
		}
		return nil
	})

	var all []state.ConditionalStartLatch
	if err := s.ConditionalStarts(func(l *state.ConditionalStartLatch) error {
		all = append(all, *l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("latches = %+v, want three", all)
	}
	for _, l := range all {
		if l.ProcessId == "restock" && l.ElementId == "empty" && (l.Met || l.Error != "boom") {
			t.Errorf("restock/empty = %+v, want not met with its failure", l)
		}
	}

	commit(t, s, func(tx *state.Tx) error { return tx.DeleteConditionalStart("restock", "low") })
	commit(t, s, func(tx *state.Tx) error {
		if _, ok, err := tx.ConditionalStart("restock", "low"); ok || err != nil {
			t.Errorf("a cleared latch = %v %v, want gone", ok, err)
		}
		return nil
	})
}
