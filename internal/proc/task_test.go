package proc

import "testing"

func TestPlanWidth(t *testing.T) {
	if PlanWidth(264, 3, 3, 8) != 2 {
		t.Fatal("pair at capacity boundary")
	}
	for _, c := range [][4]int{{263, 3, 3, 8}, {264, 2, 3, 8}, {264, 3, 2, 8}, {264, 3, 3, 7}} {
		if PlanWidth(c[0], c[1], c[2], c[3]) != 1 {
			t.Fatalf("expected serial execution for %v", c)
		}
	}
}

func TestHintFairness(t *testing.T) {
	var tab Table
	a, b, c := create(t, &tab, 0), create(t, &tab, 1), create(t, &tab, 2)
	for i := 0; i < 90; i++ {
		h, boosted, err := tab.PickWithHint(c)
		want := c
		if i%2 != 0 {
			want = []Handle{a, b, c}[(i/2)%3]
		}
		if err != OK || h != want || boosted != (i%2 == 0) {
			t.Fatalf("step %d: %v %v %v", i, h, boosted, err)
		}
		if _, ok, e := tab.PickWithHint(b); ok || e != Busy {
			t.Fatal("running task displaced")
		}
		if tab.Yield(h) != OK {
			t.Fatal("yield")
		}
	}
	stale := c
	stale.PID++
	if h, boosted, err := tab.PickWithHint(stale); err != OK || boosted || h != a {
		t.Fatal("stale hint used")
	}
}

func TestTaskBudget(t *testing.T) {
	for _, tt := range []struct {
		request, peak, free, slots, limit, estimate int
		ok                                          bool
	}{
		{0, 0, 136, 2, 64, 64, true}, {0, 0, 135, 2, 64, 64, false},
		{0, 34, 84, 2, 64, 38, true}, {0, 34, 83, 2, 64, 38, false},
		{32, 34, 72, 2, 32, 32, true}, {32, 34, 72, 1, 32, 32, false},
		{64, 63, 136, 2, 64, 64, true}, {65, 0, 4096, 16, 0, 0, false},
	} {
		l, e, ok := TaskBudget(tt.request, tt.peak, tt.free, tt.slots)
		if l != tt.limit || e != tt.estimate || ok != tt.ok {
			t.Errorf("%+v got %d %d %v", tt, l, e, ok)
		}
	}
}
