package conformance

import (
	"reflect"
	"testing"

	"github.com/pblumer/atlas/model"
)

// CON3 restart cases for the data-objects family (DATA-01 to DATA-04). Each model
// writes a data object, then waits at a service task, is restarted from the log into
// a fresh store while it waits (con3Restart also compares the data objects of every
// live scope with the live run), and is then driven on, so that an element after the
// restart reads or writes the object written before it. The registered scenarios
// data-object, data-object-fields and collection-data-object run straight through
// and never wait, so they cannot carry a restart.

// con3DataStateModel: seed sets amount = 100; record writes order = amount and moves
// it from received to approved; hold waits; load reads order into order_copy; ship
// moves the state on to shipped without writing a value.
func con3DataStateModel() []byte {
	F := con2Flow
	return con2Defs("", `<dataObject id="DO_order" name="order"><dataState name="received"/></dataObject>`+
		`<dataObjectReference id="Ref_approved" name="order" dataObjectRef="DO_order"><dataState name="approved"/></dataObjectReference>`+
		`<dataObjectReference id="Ref_read" name="order" dataObjectRef="DO_order"/>`+
		`<dataObjectReference id="Ref_shipped" name="order" dataObjectRef="DO_order"><dataState name="shipped"/></dataObjectReference>`+
		`<startEvent id="s"/>`+
		`<scriptTask id="seed"><extensionElements><zeebe:script expression="= 100" resultVariable="amount"/></extensionElements></scriptTask>`+
		`<task id="record"><dataOutputAssociation id="doa_record"><targetRef>Ref_approved</targetRef>`+
		`<assignment><from>= amount</from></assignment></dataOutputAssociation></task>`+
		con2Wait("hold")+
		`<task id="load"><dataInputAssociation id="dia_load"><sourceRef>Ref_read</sourceRef>`+
		`<assignment><to>order_copy</to></assignment></dataInputAssociation></task>`+
		`<task id="ship"><dataOutputAssociation id="doa_ship"><targetRef>Ref_shipped</targetRef></dataOutputAssociation></task>`+
		`<endEvent id="end"/>`+
		F("f1", "s", "seed")+F("f2", "seed", "record")+F("f3", "record", "hold")+
		F("f4", "hold", "load")+F("f5", "load", "ship")+F("f6", "ship", "end"))
}

// TestCON3DataObjectAndItsStateSurviveARestart (DATA-01, DATA-04): the value and data
// state written before the restart are what the input association reads after it, and
// a state-only output association after the restart moves the state on from there.
func TestCON3DataObjectAndItsStateSurviveARestart(t *testing.T) {
	got := con3Restart(t, con3DataStateModel(), 1, Complete("hold"))
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con3ExpectData(t, "DATA-01", got, []string{"order[shipped]=100"}, "order_copy", "100")
}

// TestCON3CollectionDataObjectSurvivesARestart (DATA-02): a list written into a
// collection data object before the restart is read back whole after it, and the
// object is still marked as a collection.
func TestCON3CollectionDataObjectSurvivesARestart(t *testing.T) {
	F := con2Flow
	xml := con2Defs("", `<dataObject id="DO_items" name="items" isCollection="true"/>`+
		`<dataObjectReference id="Ref_items" name="items" dataObjectRef="DO_items"/>`+
		`<startEvent id="s"/>`+
		`<scriptTask id="seed"><extensionElements><zeebe:script expression="= [10, 20, 30]" resultVariable="raw"/></extensionElements></scriptTask>`+
		`<task id="store"><dataOutputAssociation id="doa_store"><targetRef>Ref_items</targetRef>`+
		`<assignment><from>= raw</from></assignment></dataOutputAssociation></task>`+
		con2Wait("hold")+
		`<task id="load"><dataInputAssociation id="dia_load"><sourceRef>Ref_items</sourceRef>`+
		`<assignment><to>items_copy</to></assignment></dataInputAssociation></task>`+
		`<endEvent id="end"/>`+
		F("f1", "s", "seed")+F("f2", "seed", "store")+F("f3", "store", "hold")+
		F("f4", "hold", "load")+F("f5", "load", "end"))
	got := con3Restart(t, xml, 1, Complete("hold"))
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con3ExpectData(t, "DATA-02", got, []string{"items[collection]=[10,20,30]"}, "items_copy", "[10,20,30]")
}

// TestCON3FieldWritesAccrueAcrossARestart (DATA-03, DATA-04): one member is written
// before the restart and another after it; the second write keeps the first, so the
// object the engine reads back after the restart is the one it wrote before it.
func TestCON3FieldWritesAccrueAcrossARestart(t *testing.T) {
	F := con2Flow
	xml := con2Defs("", `<dataObject id="DO_order" name="order"/>`+
		`<dataObjectReference id="Ref_order" name="order" dataObjectRef="DO_order"/>`+
		`<startEvent id="s"/>`+
		`<task id="set_id"><dataOutputAssociation id="doa_id"><targetRef>Ref_order</targetRef>`+
		`<assignment><from>= "ORD-1"</from><to>id</to></assignment></dataOutputAssociation></task>`+
		con2Wait("hold")+
		`<task id="set_total"><dataOutputAssociation id="doa_total"><targetRef>Ref_order</targetRef>`+
		`<assignment><from>= 100</from><to>total</to></assignment></dataOutputAssociation></task>`+
		`<endEvent id="end"/>`+
		F("f1", "s", "set_id")+F("f2", "set_id", "hold")+F("f3", "hold", "set_total")+F("f4", "set_total", "end"))
	got := con3Restart(t, xml, 1, Complete("hold"))
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con3ExpectData(t, "DATA-03", got, []string{`order={"id":"ORD-1","total":100}`}, "", "")
}

// con3ExpectData checks the instance's data objects and, when variable is not empty,
// the value an input association copied into it.
func con3ExpectData(t *testing.T, row string, got RunResult, objects []string, variable, value string) {
	t.Helper()
	if !reflect.DeepEqual(got.DataObjects, objects) {
		t.Errorf("%s: data objects %v, want %v", row, got.DataObjects, objects)
	}
	if variable == "" {
		return
	}
	if v, ok := got.Variables[variable]; !ok || v != value {
		t.Errorf("%s: %s = %q (present %v), want %q; variables %v", row, variable, v, ok, value, got.Variables)
	}
}
