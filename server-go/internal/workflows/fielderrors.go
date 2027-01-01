package workflows

import (
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// The schema describes an input as a oneOf over every input type, and a
// layout node as one over every node type, so a single fault fails every
// alternative at each level above it. Below the inputs, a failed oneOf or
// anyOf is told by the alternative the document chose, so a fault is one
// line that names its field.

var inputsPath = []string{"on", "execute", "inputs"}

// expressionPattern is the schema's pattern for a ${{ ... }} expression.
const expressionPattern = `^\${{.*}}$`

// choiceOfInputs says whether e is a failed oneOf or anyOf below the inputs.
// A oneOf that matched twice has no causes and is told as it is.
func choiceOfInputs(e *jsonschema.ValidationError) bool {
	return isChoice(e) && len(e.Causes) > 0 &&
		len(e.InstanceLocation) > len(inputsPath) && slices.Equal(e.InstanceLocation[:len(inputsPath)], inputsPath)
}

func isChoice(e *jsonschema.ValidationError) bool {
	switch e.ErrorKind.(type) {
	case *kind.OneOf, *kind.AnyOf:
		return true
	}
	return false
}

// choiceErrors tells a failed choice; each of its causes is one alternative.
func choiceErrors(e *jsonschema.ValidationError) []string {
	at := e.InstanceLocation
	where := pointer(at) + ": "
	var declared [][]string // the alternatives of the type the document declares
	var known []string      // the types of the others
	var got any
	for _, alt := range e.Causes {
		other, missing := false, false
		own(alt, func(f *jsonschema.ValidationError) {
			switch k := f.ErrorKind.(type) {
			case *kind.Const:
				if isTypeOf(f, at) {
					other, got, known = true, k.Got, append(known, fmt.Sprint(k.Want))
				}
			case *kind.Enum:
				if isTypeOf(f, at) {
					other, got = true, k.Got
					for _, w := range k.Want {
						known = append(known, fmt.Sprint(w))
					}
				}
			case *kind.Required:
				missing = missing || len(f.InstanceLocation) == len(at) && slices.Contains(k.Missing, "type")
			}
		})
		if missing {
			return []string{where + "must have required property 'type'"}
		}
		if !other {
			var lines []string
			flatten(alt, &lines)
			declared = append(declared, lines)
		}
	}
	if len(declared) == 0 {
		if slices.Contains(at, "$meta") {
			return []string{fmt.Sprintf("%s/type: %q is not a layout node type (%s)", pointer(at), fmt.Sprint(got), strings.Join(known, ", "))}
		}
		return []string{fmt.Sprintf("%s/type: %q is not an input type the platform knows", pointer(at), fmt.Sprint(got))}
	}
	if len(known) > 0 {
		return fewest(declared)
	}
	// Forms with no type to tell them apart, as a width that is a number or
	// a percentage: the form the value has, when only something inside it is
	// wrong, else what each form asks for.
	var inside [][]string
	var asks []string
	for _, lines := range declared {
		deeper := true
		for _, l := range lines {
			if ask, ok := strings.CutPrefix(l, where); ok {
				deeper = false
				if !slices.Contains(asks, ask) {
					asks = append(asks, ask)
				}
			}
		}
		if deeper {
			inside = append(inside, lines)
		}
	}
	switch {
	case len(inside) > 0:
		return fewest(inside)
	case len(asks) == 1:
		return []string{where + asks[0]}
	}
	return []string{where + "must satisfy one of: " + strings.Join(asks, "; ")}
}

// own visits e and its causes, without those of another choice inside it.
func own(e *jsonschema.ValidationError, visit func(*jsonschema.ValidationError)) {
	visit(e)
	if isChoice(e) {
		return
	}
	for _, c := range e.Causes {
		own(c, visit)
	}
}

// isTypeOf says whether f is about the `type` of the value at a place.
func isTypeOf(f *jsonschema.ValidationError, at []string) bool {
	return len(f.InstanceLocation) == len(at)+1 && f.InstanceLocation[len(at)] == "type"
}

func fewest(alts [][]string) []string {
	return slices.MinFunc(alts, func(a, b []string) int { return len(a) - len(b) })
}
