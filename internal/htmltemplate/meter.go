package htmltemplate

import (
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"strconv"
	"text/template/parse"
)

const (
	// A step costs about half a microsecond, so a rendering that runs out of them has taken about a second.
	defaultMaxSteps = 2_000_000
	defaultMaxBuilt = 256 << 20

	// stepFunc and stepVar are the function and the variable that count the
	// steps of a list of actions. Neither can be written in a template: a
	// function name has no space in it, and the variable is declared and never
	// read.
	stepFunc = "__step"
	stepVar  = "$ step"
	argsFunc = "__args"
)

// ErrTooMuchWork is returned when a rendering takes more steps than it may, or
// its functions build more text than they may.
var ErrTooMuchWork = errors.New("template needs more work than the limit allows (loops, calls and the text its functions build)")

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// meter is the budget of one rendering. Go's template engine has none: a
// template of a few hundred bytes can loop for hours, or keep gigabytes alive in
// variables, whatever the limit on its output.
type meter struct {
	steps int // work left
	built int // bytes left for the functions to build
}

func newMeter(o Options) *meter {
	m := &meter{steps: o.MaxSteps, built: o.MaxBuilt}
	if m.steps <= 0 {
		m.steps = defaultMaxSteps
	}
	if m.built <= 0 {
		m.built = defaultMaxBuilt
	}
	return m
}

// work spends n steps. The step function is one a template can call by its name, so a negative n, which would give
// steps back, spends none.
func (m *meter) work(n int) error {
	if n < 0 {
		n = 0
	}
	if m.steps -= n; m.steps < 0 {
		return ErrTooMuchWork
	}
	return nil
}

// returnsExisting names the functions whose results are their arguments, or
// parts of them: they build nothing, so what they return is not charged.
var returnsExisting = map[string]bool{
	"default": true, "coalesce": true, "first": true, "last": true, "get": true, "slice": true, "ternary": true,
	"trim": true, "safeHTML": true, "safeURL": true, "safeCSS": true, "safeJS": true,
}

// metered returns the functions with the meter around each of them. A call
// costs one step, and one more for every KiB of text it is given; one that is
// given more text than an eighth of what is left to build fails before it runs;
// and what a function that builds returns is charged to the bytes left.
func (m *meter) metered(funcs template.FuncMap) template.FuncMap {
	out := make(template.FuncMap, len(funcs)+1)
	for name, fn := range funcs {
		out[name] = m.wrap(fn, !returnsExisting[name])
	}
	out[stepFunc] = func(n int) (string, error) { return "", m.work(n) }
	out[argsFunc] = m.wrap(evalArgs, true)
	return out
}

// evalArgs reads the arguments of html and urlquery the way html/template does: as the text they print, a missing
// value as "<no value>" (which Render removes from the output).
func evalArgs(args ...any) string {
	for i, a := range args {
		if a == nil {
			args[i] = "<no value>"
		}
	}
	return fmt.Sprint(args...)
}

func (m *meter) wrap(fn any, builds bool) any {
	v := reflect.ValueOf(fn)
	t := v.Type()
	in := make([]reflect.Type, t.NumIn())
	for i := range in {
		in[i] = t.In(i)
	}
	failed := func(err error) []reflect.Value {
		return []reflect.Value{reflect.Zero(t.Out(0)), reflect.ValueOf(&err).Elem()}
	}
	wrapped := reflect.FuncOf(in, []reflect.Type{t.Out(0), errorType}, t.IsVariadic())
	return reflect.MakeFunc(wrapped, func(args []reflect.Value) []reflect.Value {
		if !builds {
			if err := m.work(1); err != nil {
				return failed(err)
			}
		} else {
			given := 0
			for i, a := range args {
				if t.IsVariadic() && i == len(args)-1 {
					// What the call lists is as long as the template that wrote it; the elements can be big.
					for j := 0; j < a.Len(); j++ {
						given += sizeOf(a.Index(j))
					}
					continue
				}
				given += sizeOf(a)
			}
			if given > m.built/8 {
				return failed(ErrTooMuchWork)
			}
			if err := m.work(1 + given/1024); err != nil {
				return failed(err)
			}
		}
		var out []reflect.Value
		if t.IsVariadic() {
			out = v.CallSlice(args)
		} else {
			out = v.Call(args)
		}
		if builds {
			if m.built -= sizeOf(out[0]); m.built < 0 {
				return failed(ErrTooMuchWork)
			}
		}
		if len(out) == 2 {
			return out
		}
		return []reflect.Value{out[0], reflect.Zero(errorType)}
	}).Interface()
}

// sizeOf is the number of bytes a value holds: the text of a string, and the
// elements of a list or map. It looks at no element, so that a function given a
// list of a million items costs no more to meter than it costs to call.
func sizeOf(v reflect.Value) int {
	switch v.Kind() {
	case reflect.String:
		return v.Len()
	case reflect.Interface:
		if v.IsNil() {
			return 0
		}
		return sizeOf(v.Elem())
	case reflect.Slice:
		return v.Len() * int(v.Type().Elem().Size())
	case reflect.Map:
		return v.Len() * 48
	}
	return 0
}

// countSteps puts the counter at the start of every list of actions that can
// run again: the body of a template, which a call runs, and the bodies of if,
// with and range, which a loop runs for every item. It charges one step for
// every node of the list, so that a loop of many actions costs what it does. It
// is a declaration ({{$ step := __step 5}}), which prints nothing in any
// context.
func countSteps(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, n := range list.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			foldArguments(n)
		case *parse.IfNode:
			countSteps(n.List)
			countSteps(n.ElseList)
		case *parse.RangeNode:
			countSteps(n.List)
			countSteps(n.ElseList)
		case *parse.WithNode:
			countSteps(n.List)
			countSteps(n.ElseList)
		}
	}
	count := int64(len(list.Nodes) + 1)
	step := &parse.ActionNode{
		NodeType: parse.NodeAction,
		Pipe: &parse.PipeNode{
			NodeType: parse.NodePipe,
			Decl:     []*parse.VariableNode{{NodeType: parse.NodeVariable, Ident: []string{stepVar}}},
			Cmds: []*parse.CommandNode{{
				NodeType: parse.NodeCommand,
				Args: []parse.Node{
					parse.NewIdentifier(stepFunc),
					&parse.NumberNode{NodeType: parse.NodeNumber, IsInt: true, IsUint: true, IsFloat: true, Int64: count, Uint64: uint64(count), Float64: float64(count), Text: strconv.FormatInt(count, 10)},
				},
			}},
		},
	}
	list.Nodes = append([]parse.Node{step}, list.Nodes...)
}

// foldArguments turns {{html a b c}} into {{html (__args a b c)}}. html/template reads the first as
// {{_eval_args_ a b c | html}}, and _eval_args_ is a function of its own, which the meter cannot see: given a big
// value a thousand times it would build a thousand copies. With the text in one argument it has nothing to build.
func foldArguments(n *parse.ActionNode) {
	if len(n.Pipe.Cmds) != 1 || len(n.Pipe.Decl) != 0 {
		return
	}
	cmd := n.Pipe.Cmds[0]
	id, ok := cmd.Args[0].(*parse.IdentifierNode)
	if !ok || (id.Ident != "html" && id.Ident != "urlquery") || len(cmd.Args) < 3 {
		return
	}
	call := &parse.CommandNode{
		NodeType: parse.NodeCommand,
		Pos:      cmd.Pos,
		Args:     append([]parse.Node{parse.NewIdentifier(argsFunc).SetPos(id.Pos)}, cmd.Args[1:]...),
	}
	cmd.Args = []parse.Node{id, &parse.PipeNode{NodeType: parse.NodePipe, Pos: cmd.Pos, Cmds: []*parse.CommandNode{call}}}
}
