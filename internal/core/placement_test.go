package core

import "testing"

func TestPlacementOrder(t *testing.T) {
	panes := []splitCandidate{
		{id: "a", window: "one", root: "A", w: 161, h: 20},
		{id: "b", window: "one", root: "A", w: 200, h: 40},
		{id: "c", window: "two", root: "A", w: 400, h: 50},
		{id: "d", window: "three", root: "B", name: "alpha", w: 500, h: 50},
	}
	check := func(want string) {
		t.Helper()
		got := ""
		if best := chooseSplit(panes, "a", "one", "A", "alpha"); best != nil {
			got = best.id
		}
		if got != want {
			t.Fatalf("picked %q, want %q", got, want)
		}
	}
	check("a")
	panes[0].w = 160
	check("b")
	panes[1].zoomed = true
	check("c")
	panes[1].zoomed = false
	panes[0].root, panes[1].root = "B", "B"
	check("c")
	panes[0].root = ""
	check("b")
	panes[1].h = 19
	panes[2].h = 19
	check("")
	panes[0].w, panes[0].h = 80, 41
	check("a")
}
