package proc

import "testing"

func TestClosedDependencies(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edges Dependencies
		want  uint16
	}{
		{"none", Dependencies{}, 0},
		{"self", Dependencies{1}, 1},
		{"child waits on parent", Dependencies{2, 1}, 3},
		{"two readers and a writer", Dependencies{4, 4, 3}, 7},
		{"alternate writer", Dependencies{6, 1, 0}, 0},
		{"escape propagates backwards", Dependencies{2, 4, 9, 0}, 0},
		{"unrelated runnable process", Dependencies{2, 1, 0}, 3},
		{"dependent on closed set", Dependencies{2, 4, 2}, 7},
		{"highest slot", Dependencies{15: 1 << 15}, 1 << 15},
	} {
		if got := tc.edges.Closed(); got != tc.want {
			t.Errorf("%s: got %x want %x", tc.name, got, tc.want)
		}
	}
}
