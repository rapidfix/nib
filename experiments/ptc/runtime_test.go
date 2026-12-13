package ptc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *Runner {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"sub/a": "one\ntwo\nthree", "sub/b": "zero", ".hidden": "hidden", "large": strings.Repeat("x", maxFile+1), "../outside": "outside"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../outside", filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	r, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func script(code string) json.RawMessage {
	args, _ := json.Marshal(map[string]string{"code": code})
	return args
}

func TestDirectAndSDK(t *testing.T) {
	r := fixture(t)
	for _, tc := range []struct{ name, args, expr, want string }{
		{"list", `{"path":"."}`, `sdk.list(".")`, `["large","sub/"]`},
		{"read", `{"path":"sub/a"}`, `sdk.read("sub/a")`, `"one\ntwo\nthree"`},
		{"search", `{"path":"sub/a","query":"tw"}`, `sdk.search("sub/a","tw")`, `[{"line":2,"text":"two"}]`},
		{"search", `{"path":"sub/a","query":"none"}`, `sdk.search("sub/a","none")`, `[]`},
	} {
		direct, err := r.Call(t.Context(), tc.name, json.RawMessage(tc.args))
		if err != nil || string(direct) != tc.want {
			t.Fatalf("%s direct: %s %v", tc.name, direct, err)
		}
		got, err := r.Call(t.Context(), "run_code", script("return "+tc.expr))
		if err != nil || string(got) != tc.want {
			t.Fatalf("%s SDK: %s %v", tc.name, got, err)
		}
	}
	got, err := r.Call(t.Context(), "run_code", script(`return sdk.list("sub").map(f=>sdk.search("sub/"+f,"t").length)`))
	if err != nil || string(got) != "[2,0]" {
		t.Fatalf("aggregate: %s %v", got, err)
	}
}

func TestBounds(t *testing.T) {
	r := fixture(t)
	for _, path := range []string{"../outside", "/outside", ".hidden", "escape", "large", "sub/../large"} {
		if _, err := r.Call(t.Context(), "read", json.RawMessage(`{"path":"`+path+`"}`)); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, code := range []string{
		`return sdk.read("escape")`,
		`return sdk.read({})`,
		`return sdk.run_code("return 1")`,
		`return require("fs")`,
		`return 'x'.repeat(65536)`,
		`for(let i=0;i<33;i++) sdk.list("."); return true`,
		`return undefined`,
		`return (`,
	} {
		if _, err := r.Call(t.Context(), "run_code", script(code)); err == nil {
			t.Errorf("accepted %q", code)
		}
	}
}

func TestTimeoutAndIsolation(t *testing.T) {
	r := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err := r.Call(ctx, "run_code", script(`globalThis.leak=1; while(true){}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	got, err := r.Call(t.Context(), "run_code", script(`return typeof leak`))
	if err != nil || string(got) != `"undefined"` {
		t.Fatalf("fresh VM: %s %v", got, err)
	}
}
