package proc

// PlanWidth is an advisory upper bound, not a reservation. The coordinator
// keeps one gate pipe, each worker needs a result pipe and one file object.
// Charge both images at the hard cap, even before any history is available.
// A single step uses the original inline or task-fork path without pipes.
func PlanWidth(freePages, slots, pipes, objects int) int {
	if slots > 2 && freePages >= 2*2*64+8 && pipes >= 3 && objects >= 8 {
		return 2
	}
	return 1
}

// PickWithHint consumes a single dispatch hint. A boosted turn never advances
// the ordinary cursor. At least one regular pick separates any two boosts.
func (t *Table) PickWithHint(h Handle) (Handle, bool, Error) {
	if t.current.PID == 0 && h.PID != 0 && !t.owedRound {
		if e, status := t.lookup(h); status == OK && e.state == Runnable {
			e.state = Running
			t.current = h
			t.owedRound = true
			return h, true, OK
		}
	}
	next, err := t.Pick()
	return next, false, err
}

// TaskBudget bounds each image independently. During exec the old and
// candidate images coexist. Keep one process slot and eight pages spare.
// Use the observed peak for admission only, never to shrink the hard cap.
func TaskBudget(request, observed, freePages, freeSlots int) (limit, estimate int, ok bool) {
	if request < 0 || request > 64 {
		return 0, 0, false
	}
	limit = request
	if limit == 0 {
		limit = 64
	}
	estimate = limit
	if observed > 0 && observed+4 < limit {
		estimate = observed + 4
	}
	return limit, estimate, freeSlots > 1 && freePages >= 2*estimate+8
}
