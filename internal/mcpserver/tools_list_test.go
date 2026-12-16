package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestToolsList(t *testing.T) {
	h := newHarness(t, nil)
	res, err := h.Session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	total := 0
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if !strings.HasPrefix(tool.Description, "Example: `"+tool.Name+"(") {
			t.Errorf("%s: description starts %q", tool.Name, tool.Description[:min(40, len(tool.Description))])
		}
		if len(tool.Description) > 1024 {
			t.Errorf("%s: description is %d B", tool.Name, len(tool.Description))
		}
		total += len(tool.Description)
		b, _ := json.Marshal(tool.InputSchema)
		var s map[string]any
		if err := json.Unmarshal(b, &s); err != nil || s["additionalProperties"] != false {
			t.Errorf("%s: schema %s", tool.Name, b)
		}
	}
	if total >= 8000 {
		t.Errorf("descriptions total %d B", total)
	}
	// The SDK lists tools sorted by name; spec §2.1's order is the registration order in New.
	want := []string{"ctx_execute", "ctx_batch", "ctx_search", "ctx_index", "ctx_resume", "ctx_purge", "ctx_stats", "ctx_doctor", "ctx_upgrade"}
	sorted := slices.Sorted(slices.Values(want))
	if !slices.Equal(names, sorted) {
		t.Fatalf("tools = %v, want %v", names, sorted)
	}
}

func TestStatsDoctorUpgradeStrict(t *testing.T) {
	h := newHarness(t, nil)
	for _, name := range []string{"ctx_stats", "ctx_doctor", "ctx_upgrade"} {
		want := name + `: Unknown field "x". Fix: use "queries". Correct call: ` + name + "({})"
		if out, isErr := h.call(name, `{"x":1}`); !isErr || out != want {
			t.Errorf("%s: isErr=%v %q", name, isErr, out)
		}
	}
}
