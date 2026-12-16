package pages

import (
	"encoding/json"
	"strconv"
	"strings"
)

// checkRefs rejects schemas the validator can't handle safely. The JSON Schema library
// has no recursion guard, so a $ref loop that never moves into the data (such as
// {"$ref": "#"}) would recurse until the whole hub crashes. Loops through "properties"
// or "items" are fine: they stop when the data does. Every keyword that applies a schema
// to the same piece of data is an edge here; one left out is a way to crash the hub.
//
// Only local references ("#", "#/$defs/Item") are allowed; that's what Pydantic and
// most generators produce.
func checkRefs(raw json.RawMessage) error {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return err
	}

	// Collect every object in the document by its JSON pointer.
	nodes := map[string]map[string]any{}
	var walk func(ptr string, v any)
	walk = func(ptr string, v any) {
		switch x := v.(type) {
		case map[string]any:
			nodes[ptr] = x
			for k, child := range x {
				walk(ptr+"/"+escapePointer(k), child)
			}
		case []any:
			for i, child := range x {
				walk(ptr+"/"+strconv.Itoa(i), child)
			}
		}
	}
	walk("", root)

	// Edges join schemas that apply to the same piece of data.
	edges := map[string][]string{}
	for ptr, n := range nodes {
		for _, kw := range []string{"not", "if", "then", "else"} {
			if _, ok := n[kw].(map[string]any); ok {
				edges[ptr] = append(edges[ptr], ptr+"/"+kw)
			}
		}
		for _, kw := range []string{"allOf", "anyOf", "oneOf"} {
			if arr, ok := n[kw].([]any); ok {
				for i := range arr {
					edges[ptr] = append(edges[ptr], ptr+"/"+kw+"/"+strconv.Itoa(i))
				}
			}
		}
		// "dependencies" is the older spelling: there a value is a schema or a list of names.
		for _, kw := range []string{"dependentSchemas", "dependencies"} {
			if deps, ok := n[kw].(map[string]any); ok {
				for k, dep := range deps {
					if _, isSchema := dep.(map[string]any); isSchema {
						edges[ptr] = append(edges[ptr], ptr+"/"+kw+"/"+escapePointer(k))
					}
				}
			}
		}
		if _, ok := n["$dynamicRef"]; ok {
			return inputErr("data_schema can't use $dynamicRef")
		}
		if ref, ok := n["$ref"].(string); ok {
			if ref != "#" && !strings.HasPrefix(ref, "#/") {
				return inputErr("data_schema can only use local $ref such as \"#/$defs/Item\", not %q", ref)
			}
			target := strings.TrimPrefix(ref, "#")
			if _, ok := nodes[target]; !ok {
				return inputErr("data_schema has a $ref to %q, which doesn't exist", ref)
			}
			edges[ptr] = append(edges[ptr], target)
		}
	}

	// Depth-first search for a cycle along those edges.
	const (
		unseen = iota
		active
		done
	)
	state := map[string]int{}
	var visit func(ptr string) error
	visit = func(ptr string) error {
		switch state[ptr] {
		case active:
			return inputErr("data_schema has a $ref loop at %q that never reaches the data", "#"+ptr)
		case done:
			return nil
		}
		state[ptr] = active
		for _, next := range edges[ptr] {
			if err := visit(next); err != nil {
				return err
			}
		}
		state[ptr] = done
		return nil
	}
	for ptr := range nodes {
		if err := visit(ptr); err != nil {
			return err
		}
	}
	return nil
}

// escapePointer escapes a key for a JSON pointer (RFC 6901).
func escapePointer(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}
