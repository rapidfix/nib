package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMockComparison(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "loop"), 0700); err != nil {
		t.Fatal(err)
	}
	for f, text := range map[string]string{
		"a.go":      "func Parse() {}\nfunc (r Registry) Save() {}",
		"b.go":      "func NewRegistry() {}\nfunc private() {}",
		"c_test.go": "func TestRegistry() {}",
	} {
		if err := os.WriteFile(filepath.Join(root, "loop", f), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for program, want := range map[bool]int{false: 4, true: 2} {
		res, err := run(root, "mock", 0, program)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Turns) != want || res.Answer != expected {
			t.Fatalf("program=%t: got %d turns and %q", program, len(res.Turns), res.Answer)
		}
		for i, turn := range res.Turns {
			var req request
			if err := json.Unmarshal(turn.Request, &req); err != nil {
				t.Fatal(err)
			}
			if len(req.Messages) != 2+i*2 || len(req.Tools) == 0 {
				t.Fatalf("turn %d missing history or tool schemas", i)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(root, "loop", "extra.go"), []byte("func Extra() {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if res, err := run(root, "mock", 0, true); err == nil || res.Answer != "Extra,NewRegistry,Parse" {
		t.Fatal("expected mismatch from additional function")
	}
}
