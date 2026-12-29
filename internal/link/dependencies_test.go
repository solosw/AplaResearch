package link

import (
	"slices"
	"testing"
)

func TestDependencyOrder(t *testing.T) {
	graph := map[string][]string{"parent": {"one", "two"}, "one": {"shared"}, "two": {"shared"}, "shared": nil, "bad": {"absent"}}
	order, err := DependencyOrder([]string{"parent", "two"}, graph)
	if err != nil || !slices.Equal(order, []string{"shared", "one", "two", "parent"}) {
		t.Fatalf("%v %v", order, err)
	}
	if _, err := DependencyOrder([]string{"bad"}, graph); err == nil {
		t.Fatal("accepted missing dependency")
	}
	graph["shared"] = []string{"parent"}
	if _, err := DependencyOrder([]string{"parent"}, graph); err == nil {
		t.Fatal("accepted cycle")
	}
}

func TestParseDependencies(t *testing.T) {
	for _, input := range []string{"null", "{}", `["Demo"]`, `["a","A"]`, `["apla.storage"]`, `["CON.txt"]`, `["../../other"]`, `[null]`} {
		if _, err := ParseDependencies("demo", []byte(input)); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	if _, err := ParseDependencies("apla.plugins", nil); err == nil {
		t.Fatal("accepted reserved ID")
	}
	if !(Plugin{ID: "a"}).Equal(Plugin{ID: "a", Dependencies: []string{}}) || (Plugin{ID: "a"}).Equal(Plugin{ID: "a", Dependencies: []string{"b"}}) {
		t.Fatal("unexpected plugin equality")
	}
}
