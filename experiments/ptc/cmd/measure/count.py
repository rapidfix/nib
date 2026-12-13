"""Count compact JSON for the first trial, including replayed history each turn."""
import json
import sys

import tiktoken

encoding = tiktoken.get_encoding("cl100k_base")


def tokens(obj):
    text = json.dumps(obj, ensure_ascii=False, separators=(",", ":"))
    return len(encoding.encode_ordinary(text))


report = json.load(sys.stdin)
for mode in ("ordinary", "ptc"):
    turns = report[mode]["turns"]
    inputs = sum(tokens(t["request"]) for t in turns)
    outputs = sum(tokens(t["response"]) for t in turns)
    print(f"{mode}: input={inputs} output={outputs} total={inputs + outputs}")
