package proc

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
