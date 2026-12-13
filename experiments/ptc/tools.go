// Package ptc is a local experiment for trusted code and curated repository trees.
// It does not isolate memory or preempt native routines. Do not expose it to
// untrusted callers or point it at trees containing secrets or special mounts.
package ptc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxFile    = 256 << 10
	maxOutput  = 64 << 10
	maxEntries = 512
)

type Runner struct{ root *os.Root }

func New(root string) (*Runner, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	return &Runner{dir}, nil
}

func (r *Runner) Close() error { return r.root.Close() }

type Definition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type tool struct {
	name, description string
	args              []string
}

var tools = []tool{
	{"list", "Sorted names in one directory (use '.' for root), with trailing / for directories.", []string{"path"}},
	{"read", "Return one UTF-8 file as a string.", []string{"path"}},
	{"search", "Return [{line,text}] for literal matches in one file. Lines start at 1.", []string{"path", "query"}},
}

func (r *Runner) SDK() string {
	var b strings.Builder
	for _, t := range tools {
		fmt.Fprintf(&b, "sdk.%s(%s) - %s\n", t.name, strings.Join(t.args, ", "), t.description)
	}
	return b.String()
}

func (t tool) definition() Definition {
	props := map[string]any{}
	for _, a := range t.args {
		props[a] = map[string]string{"type": "string"}
	}
	params, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": t.args, "additionalProperties": false})
	return Definition{t.name, t.description, params}
}

func (r *Runner) codeTool() tool {
	return tool{"run_code", "Run a synchronous JavaScript function body. Return a JSON value. Use relative paths and string arguments.\n" + r.SDK(), []string{"code"}}
}

func (r *Runner) Definitions() []Definition {
	var defs []Definition
	for _, t := range tools {
		defs = append(defs, t.definition())
	}
	return append(defs, r.codeTool().definition())
}

func (r *Runner) Call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(args) > maxOutput {
		return nil, errors.New("arguments too large")
	}
	for _, t := range append(tools, r.codeTool()) {
		if t.name != name {
			continue
		}
		var input map[string]string
		if json.Unmarshal(args, &input) != nil || len(input) != len(t.args) {
			return nil, errors.New("invalid arguments")
		}
		values := make([]string, len(t.args))
		for i, k := range t.args {
			values[i] = input[k]
			if values[i] == "" {
				return nil, fmt.Errorf("missing or empty %s", k)
			}
		}
		if name == "run_code" {
			return r.run(ctx, values[0])
		}
		return r.invoke(t, values)
	}
	return nil, errors.New("unknown tool")
}

func (r *Runner) invoke(t tool, args []string) (json.RawMessage, error) {
	path := args[0]
	if !fs.ValidPath(path) || strings.Contains(path, "\\") {
		return nil, errors.New("invalid path")
	}
	// Deny symlink aliases and hidden components even within the root.
	if path != "." {
		prefix := ""
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, ".") {
				return nil, errors.New("hidden path")
			}
			prefix += part
			info, err := r.root.Lstat(prefix)
			if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
				return nil, errors.New("unavailable path")
			}
			prefix += "/"
		}
	}
	f, err := r.root.Open(path)
	if err != nil {
		return nil, errors.New("cannot open path")
	}
	defer f.Close()
	if t.name == "list" {
		entries, err := f.ReadDir(maxEntries + 1)
		if err != nil && err != io.EOF {
			return nil, errors.New("cannot list directory")
		}
		if len(entries) > maxEntries {
			return nil, errors.New("too many entries")
		}
		names := []string{}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if e.IsDir() {
				names = append(names, e.Name()+"/")
			} else if e.Type().IsRegular() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		return encode(names)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile || !utf8.Valid(data) {
		return nil, errors.New("expected UTF-8 file up to 256 KiB")
	}
	if t.name == "read" {
		return encode(string(data))
	}
	type match struct {
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	matches := []match{}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, args[1]) {
			if len(matches) >= maxEntries {
				return nil, errors.New("too many matches")
			}
			matches = append(matches, match{i + 1, line})
		}
	}
	return encode(matches)
}

func encode(value any) (json.RawMessage, error) {
	data, err := json.Marshal(value)
	if len(data) > maxOutput {
		return nil, errors.New("result exceeds 64 KiB")
	}
	return data, err
}
