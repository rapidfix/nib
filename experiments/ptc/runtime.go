package ptc

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

const maxCalls = 32

func (r *Runner) run(parent context.Context, code string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	vm := goja.New()
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	vm.SetMaxCallStackSize(256)
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()

	// JSON is the only bridge. No Go object or host error crosses into JS.
	parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
	sdk := vm.NewObject()
	remaining := maxCalls
	for _, t := range tools {
		err := sdk.Set(t.name, func(call goja.FunctionCall) goja.Value {
			if remaining == 0 || ctx.Err() != nil {
				panic(vm.NewTypeError("SDK budget exhausted"))
			}
			remaining--
			if len(call.Arguments) != len(t.args) {
				panic(vm.NewTypeError("wrong argument count"))
			}
			args := make([]string, len(t.args))
			for i, v := range call.Arguments {
				s, ok := v.(goja.String)
				if !ok || s.Length() == 0 || s.Length() > maxOutput {
					panic(vm.NewTypeError("expected nonempty string"))
				}
				args[i] = s.String()
			}
			data, err := r.invoke(t, args)
			if err != nil {
				panic(vm.NewTypeError("%s", err))
			}
			value, err := parse(goja.Undefined(), vm.ToValue(string(data)))
			if err != nil {
				panic(vm.NewTypeError("invalid SDK result"))
			}
			return value
		})
		if err != nil {
			return nil, err
		}
	}
	if err := vm.Set("sdk", sdk); err != nil {
		return nil, err
	}
	if err := vm.Set("body", code); err != nil {
		return nil, err
	}
	result, err := vm.RunString(`JSON.stringify(Function('"use strict";\n'+body)())`)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("JavaScript or SDK call failed")
	}
	s, ok := result.(goja.String)
	if !ok || s.Length() > maxOutput {
		return nil, errors.New("return a JSON value up to 64 KiB")
	}
	raw := json.RawMessage(s.String())
	if len(raw) > maxOutput || !json.Valid(raw) {
		return nil, errors.New("invalid or oversized JSON result")
	}
	return raw, nil
}
