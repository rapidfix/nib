// Command measure compares serialized tool calls and one JavaScript call on nib's loop package.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"nib/experiments/ptc"
)

const prompt = "List loop/ and search each non-test .go file there for 'func '. Return only the exported package-level function names (exclude methods), sorted and comma-separated without spaces."
const expected = "NewRegistry,Parse"

const script = `const names = [];
for (const f of sdk.list("loop")) {
  if (!f.endsWith(".go") || f.endsWith("_test.go")) continue;
  for (const hit of sdk.search("loop/" + f, "func ")) {
    const m = /^func ([A-Z]\w*)\(/.exec(hit.text);
    if (m) names.push(m[1]);
  }
}
return names.sort().join(",");`

type function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type call struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Calls   []call `json:"tool_calls,omitempty"`
	ID      string `json:"tool_call_id,omitempty"`
}
type request struct {
	Model       string    `json:"model"`
	Messages    []message `json:"messages"`
	Tools       []any     `json:"tools"`
	Parallel    bool      `json:"parallel_tool_calls"`
	Temperature int       `json:"temperature"`
}
type turn struct {
	Request  json.RawMessage `json:"request"`
	Response message         `json:"response"`
}
type result struct {
	Answer string  `json:"answer"`
	Turns  []turn  `json:"turns"`
	Wall   float64 `json:"wall_ms"`
	Raw    float64 `json:"raw_ms"`
}

var exported = regexp.MustCompile(`^func ([A-Z]\w*)\(`)

// The mock decides its next action from actual tool results in the conversation.
func mock(messages []message, program bool) (message, error) {
	reply := message{Role: "assistant"}
	invoke := func(name string, args map[string]string) message {
		data, _ := json.Marshal(args)
		reply.Calls = []call{{fmt.Sprintf("call_%d", len(messages)/2), "function", function{name, string(data)}}}
		return reply
	}
	if len(messages) == 2 {
		if program {
			return invoke("run_code", map[string]string{"code": script}), nil
		}
		return invoke("list", map[string]string{"path": "loop"}), nil
	}
	if program {
		err := json.Unmarshal([]byte(messages[3].Content), &reply.Content)
		return reply, err
	}
	var files []string
	if err := json.Unmarshal([]byte(messages[3].Content), &files); err != nil {
		return reply, err
	}
	var names []string
	i := 5
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		if i >= len(messages) {
			return invoke("search", map[string]string{"path": "loop/" + f, "query": "func "}), nil
		}
		var hits []struct{ Text string }
		if err := json.Unmarshal([]byte(messages[i].Content), &hits); err != nil {
			return reply, err
		}
		for _, hit := range hits {
			if m := exported.FindStringSubmatch(hit.Text); m != nil {
				names = append(names, m[1])
			}
		}
		i += 2
	}
	slices.Sort(names)
	reply.Content = strings.Join(names, ",")
	return reply, nil
}

func run(root, model string, delay time.Duration, program bool) (result, error) {
	var res result
	start := time.Now()
	var slept time.Duration
	r, err := ptc.New(root)
	if err != nil {
		return res, err
	}
	defer r.Close()
	system := "Use one tool call per turn until you have the answer."
	req := request{Model: model, Messages: []message{{Role: "system", Content: system}, {Role: "user", Content: prompt}}}
	allowed := map[string]bool{}
	for _, d := range r.Definitions() {
		if (d.Name == "run_code") != program {
			continue
		}
		allowed[d.Name] = true
		req.Tools = append(req.Tools, map[string]any{"type": "function", "function": map[string]any{"name": d.Name, "description": d.Description, "parameters": d.Parameters}})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for len(res.Turns) < 16 {
		body, err := json.Marshal(req)
		if err != nil {
			return res, err
		}
		var reply message
		if model == "mock" {
			before := time.Now()
			time.Sleep(delay)
			slept += time.Since(before)
			reply, err = mock(req.Messages, program)
		} else {
			reply, err = complete(ctx, body)
		}
		if err != nil {
			return res, err
		}
		res.Turns = append(res.Turns, turn{body, reply})
		if len(reply.Calls) == 0 {
			res.Answer = strings.TrimSpace(reply.Content)
			if res.Answer != expected {
				return res, fmt.Errorf("expected %q, got %q", expected, res.Answer)
			}
			elapsed := time.Since(start)
			res.Wall = float64(elapsed) / 1e6
			res.Raw = float64(elapsed-slept) / 1e6
			return res, nil
		}
		c := reply.Calls[0]
		if len(reply.Calls) != 1 || !allowed[c.Function.Name] {
			return res, fmt.Errorf("expected one advertised tool call")
		}
		out, err := r.Call(ctx, c.Function.Name, json.RawMessage(c.Function.Arguments))
		if err != nil {
			return res, err
		}
		req.Messages = append(req.Messages, reply, message{Role: "tool", ID: c.ID, Content: string(out)})
	}
	return res, fmt.Errorf("turn limit exceeded")
}

func main() {
	root := flag.String("root", "../..", "nib repository root")
	trials := flag.Int("trials", 5, "odd number of paired runs")
	delay := flag.Duration("delay", 50*time.Millisecond, "simulated delay per mock generation")
	model := flag.String("model", "mock", "mock or a model served by LocalAI")
	flag.Parse()
	if *trials < 1 || *trials%2 == 0 || *delay < 0 {
		log.Fatal("use positive odd trials and nonnegative delay")
	}
	if *model != "mock" {
		*delay = 0
	}
	report := map[string]any{"model": *model, "trials": *trials, "delay_ms": float64(*delay) / 1e6}
	modes := []string{"ordinary", "ptc"}
	walls, raw := map[string][]float64{}, map[string][]float64{}
	for i := 0; i < *trials; i++ {
		for _, mode := range modes {
			res, err := run(*root, *model, *delay, mode == "ptc")
			if err != nil {
				log.Fatalf("%s trial %d: %v", mode, i+1, err)
			}
			walls[mode] = append(walls[mode], res.Wall)
			raw[mode] = append(raw[mode], res.Raw)
			if i == 0 {
				report[mode] = res
			}
		}
		slices.Reverse(modes)
	}
	for _, mode := range modes {
		res := report[mode].(result)
		slices.Sort(walls[mode])
		slices.Sort(raw[mode])
		res.Wall = walls[mode][*trials/2]
		res.Raw = raw[mode][*trials/2]
		report[mode] = res
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		log.Fatal(err)
	}
}
