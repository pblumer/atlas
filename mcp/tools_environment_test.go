package mcp_test

import (
	"strings"
	"testing"
)

// Environment values over MCP go through the HTTP routes
// (ADR-draft-environment-values-conditional-start): a value is set, listed and removed,
// and a value left out is the caller's error, not a removal.
func TestEnvironmentValuesViaTools(t *testing.T) {
	atlas := newAtlas(t)
	set := callOne(t, atlas, "atlas_set_environment_value", map[string]any{"name": "stock", "value": 12})
	if !strings.Contains(set, `"changed":true`) {
		t.Fatalf("set = %s, want changed", set)
	}
	if list := callOne(t, atlas, "atlas_environment_values", map[string]any{}); !strings.Contains(list, `"name":"stock"`) {
		t.Fatalf("list = %s, want stock", list)
	}
	if removed := callOne(t, atlas, "atlas_remove_environment_value", map[string]any{"name": "stock"}); !strings.Contains(removed, `"changed":true`) {
		t.Fatalf("remove = %s, want changed", removed)
	}
	for i, args := range []map[string]any{
		{"name": "stock"},
		{"name": "stock", "value": nil},
		{"value": 1},
	} {
		if _, isErr := toolText(t, result(t, run(t, atlas, callTool(10+i, "atlas_set_environment_value", args))[0])); !isErr {
			t.Errorf("set with %v was accepted", args)
		}
	}
	if _, isErr := toolText(t, result(t, run(t, atlas, callTool(20, "atlas_remove_environment_value", map[string]any{}))[0])); !isErr {
		t.Error("remove without a name was accepted")
	}
}
