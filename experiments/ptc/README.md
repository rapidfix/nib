# LAI-36 · Programmatic tool calling in nib

**Drop the full SDK for now.** One JavaScript call kept intermediate search
results out of the conversation. The scripted run leaves two questions open.
Can a local model write the program reliably? Does it finish sooner when
ordinary tools can run in parallel?

This standalone Go module leaves nib's chat behavior unchanged. LocalAI's
`/v1/models` timed out twice, after 4 and 8 seconds. All results below come
from a scripted assistant. Model accuracy and inference speed remain unknown.

## Task and comparison

At nib revision `8958aa5`, list `loop/`, search each non-test Go file for
`func `, and return sorted exported package-level function names, excluding
methods. Both paths returned `NewRegistry,Parse`. The harness rejects any
other answer. The matching pattern covers this fixture and can miss generic
functions or Unicode names in other packages.

Both paths used the same read-only Go handlers and performed one directory
listing and five searches. Ordinary calls exposed `list`, `read` and `search`
and returned each result to the assistant. The other path exposed only
`run_code`. A fresh Goja VM ran a hand-written JavaScript function body
against `sdk.list` and `sdk.search`, returning only the joined names. The
tool descriptions and SDK reference come from the same definitions.

## Scripted results

| Metric | Ordinary | `run_code` | Change |
| --- | ---: | ---: | ---: |
| Assistant turns including final answer | 7 | 2 | −71.4% |
| Input tokens | 5,950 | 598 | −89.9% |
| Output tokens | 263 | 177 | −32.7% |
| Total tokens | 6,213 | 775 | −87.5% |
| Median wall time, 50 ms per turn, 11 pairs | 385.250 ms | 113.094 ms | −70.6% |
| Median wall time, no delay, 101 pairs | 1.918 ms | 2.088 ms | +8.8% |

The harness alternated run order within each series. Five fewer turns
removed 250 ms of scheduled sleep. With sleep disabled, the JavaScript
path took about 0.17 ms longer. The harness requires one call per turn.
A model that batches all five searches after listing could finish in
three turns, including the answer.

Token estimates sum compact JSON requests and assistant responses from
the first pair, counting tool schemas and replayed history on every request.
The run used `cl100k_base` via `tiktoken-go/tokenizer` v0.4.0. The Python
counter below uses the same encoding and serialization. A model's chat
template, tokenizer and prompt caching can change actual costs.

## Reproduce

From the repository root, use Go 1.24 or newer and Python with `tiktoken`
installed. The report includes the first pair of transcripts and median
timings. Pass the same report to the token counter.

```sh
cd experiments/ptc
go test ./...
report=$(go run ./cmd/measure -model mock -trials 11 -delay 50ms)
printf '%s\n' "$report" | python3 -m json.tool
printf '%s\n' "$report" | python3 cmd/measure/count.py
go run ./cmd/measure -model mock -trials 101 -delay 0
```

**Use trusted code and a curated tree only.** The VM runs in-process.
The one-second interrupt, 32-call budget and 64 KiB result limit leave
memory allocation and native execution unbounded. Keep secrets and special
mounts out of reach. A live run with `-model MODEL_ID` sends repository
content to LocalAI and executes model-generated JavaScript. Use a disposable
isolated environment and a trusted local server. The default endpoint is
localhost port 8080. Use `-endpoint` to set the full chat completions URL.

## When to revisit

Compare a tool-capable LocalAI model against parallel ordinary calls on
single-file lookups, multi-file searches and dependent reads. Track exact
answers, failures, retries, model-reported tokens and end-to-end time.
Revisit the SDK if repeated paired runs maintain accuracy and reduce both
median wall time and token use across multi-step tasks. Require process
isolation and enforceable resource limits before accepting untrusted code.

For an opt-in trial, register `run_code` in `toolOptions` in
[`chat/session.go`](../../chat/session.go) through `withTool` in
[`chat/schema_budget.go`](../../chat/schema_budget.go) so its schema counts
toward the budget. Route each nested operation through
`decideToolCallForTurn` with the current turn's approval state. Approval of
the outer script must never grant blanket access to its tools.
