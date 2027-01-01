package workflows

import (
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// fieldErrors validates a workflow with these inputs (flow YAML).
func fieldErrors(t *testing.T, s *Schema, inputs string) []string {
	t.Helper()
	doc, err := jsonv.ParseYAML("on: {execute: {inputs: " + inputs + "}}\njobs: {main: {steps: [{run: 'true'}]}}\n")
	if err != nil {
		t.Fatal(err)
	}
	v := s.Validate(t.Context(), doc)
	if v.OK == nil || *v.OK != (len(v.Errors) == 0) {
		t.Fatal(v)
	}
	return v.Errors
}

// An input error names the field and the rule it breaks, once, not what
// every input type the oneOf tried would have needed.
func TestInputErrorsNameTheField(t *testing.T) {
	s := NewSchema(schemaPlatform(t, true))
	const in = "/on/execute/inputs/"
	account := func(def string) string {
		return `{resource: {type: compute-clusters, label: Cluster}, sched: {type: group, label: Scheduler, items: {slurm: {type: group, label: SLURM, items: {account: {type: slurm-accounts, label: Account, resource: '${{ inputs.resource }}', default: ` + def + `}}}}}}`
	}
	for _, c := range []struct {
		name, inputs string
		want         []string
	}{
		{"a field two groups down", account("proj123"), []string{in + "sched/items/slurm/items/account/default: must be an expression, written ${{ ... }}"}},
		{"the same, written as asked", account(`'${{ "proj123" }}'`), nil},
		{"a field of a step", `{one: {type: step, title: One, options: {n: {type: string, bogus: 1}}}}`, []string{in + `one/options/n: must NOT have additional properties ("bogus")`}},
		{"two fields", `{b: {type: string, label: 5}, a: {type: slurm-accounts}}`, []string{in + "a: must have required property 'resource'", in + "b/label: must be string"}},
		{"an unknown type in a group", `{g: {type: group, items: {x: {type: nosuchtype}}}}`, []string{in + `g/items/x/type: "nosuchtype" is not an input type the platform knows`}},
		{"no type", `{x: {label: X, bogus: 1}}`, []string{in + "x: must have required property 'type'"}},
		{"not an object", `{x: 5}`, []string{in + "x: must be object"}},
		{"a type with two forms", `{x: {type: dropdown, options: [a], bogus: 1}}`, []string{in + `x: must NOT have additional properties ("bogus")`}},
		{"layout nodes", `{$meta: {layout: {type: stack, children: [{type: columns, children: []}, {type: field, field: a, span: 99}, {type: field, field: b, span: {sm: 99}}]}}, a: {type: string}, b: {type: string, width: wide}}`, []string{
			in + `$meta/layout/children/0/type: "columns" is not a layout node type (field, stack, grid, section)`,
			in + "$meta/layout/children/1/span: must satisfy one of: must be <= 12; must be object",
			in + "$meta/layout/children/2/span/sm: must be <= 12",
			in + `b/width: must satisfy one of: must be number; must match pattern "^(100|[1-9]\d?(\.\d+)?)%$"`,
		}},
	} {
		if got := fieldErrors(t, s, c.inputs); !slices.Equal(got, c.want) {
			t.Errorf("%s\n got:  %s\n want: %s", c.name, strings.Join(got, "\n       "), strings.Join(c.want, "\n       "))
		}
	}
}

// A fault outside the inputs is told beside one inside them.
func TestErrorsOutsideTheInputsStay(t *testing.T) {
	doc, _ := jsonv.ParseYAML("on: {execute: {inputs: {x: {type: string, label: 5}}}}\njobs: {a: {steps: [{run: 5}]}}\n")
	got := NewSchema(schemaPlatform(t, true)).Validate(t.Context(), doc).Errors
	if want := []string{"/jobs/a/steps/0/run: must be string", "/on/execute/inputs/x/label: must be string"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}
