package proc

import "testing"

func TestParentWaitAndOrphan(t *testing.T) {
	var tab Table
	parent := create(t, &tab, 0)
	if _, e := tab.AllocChild(parent); e != WrongState {
		t.Fatal(e)
	}
	if _, e := tab.WaitChild(parent); e != WrongState {
		t.Fatal(e)
	}
	if _, _, e := tab.ReapChild(parent, parent); e != WrongState {
		t.Fatal(e)
	}
	tab.Pick()
	if _, e := tab.WaitChild(parent); e != NoChildren {
		t.Fatal(e)
	}
	child, e := tab.AllocChild(parent)
	if e != OK {
		t.Fatal(e)
	}
	s, e := tab.Get(child)
	if e != OK || s.Parent != parent || s.State != Embryo {
		t.Fatal(s, e)
	}
	if _, e = tab.WaitChild(parent); e != WouldBlock {
		t.Fatal(e)
	}
	if e = tab.Publish(child, resources(1)); e != OK {
		t.Fatal(e)
	}
	if _, _, e = tab.ReapChild(parent, child); e != WrongState {
		t.Fatal(e)
	}
	tab.Sleep(parent, 99)
	h, e := tab.Pick()
	if e != OK || h != child {
		t.Fatal(h, e)
	}
	tab.Exit(child, 42)
	// Exit preserves the child's resources until parent copies status and reaps.
	s, e = tab.Get(child)
	if e != OK || s.State != Zombie || s.Parent != parent {
		t.Fatal(s, e)
	}
	tab.Wake(99)
	tab.Pick()
	before := tab
	s, e = tab.WaitChild(parent)
	if e != OK || s.Handle != child || s.ExitCode != 42 || tab != before {
		t.Fatal(s, e)
	}
	r, code, e := tab.ReapChild(parent, child)
	if e != OK || r != resources(1) || code != 42 {
		t.Fatal(r, code, e)
	}
	if _, e = tab.WaitChild(parent); e != NoChildren {
		t.Fatal(e)
	}
	if _, _, e = tab.ReapChild(parent, child); e != StaleHandle {
		t.Fatal(e)
	}
	// Abort leaves no child, and reused slots cannot satisfy an old relationship.
	x, e := tab.AllocChild(parent)
	if e != OK {
		t.Fatal(e)
	}
	tab.Abort(x)
	if _, e = tab.WaitChild(parent); e != NoChildren {
		t.Fatal(e)
	}
	orphan, e := tab.AllocChild(parent)
	if e != OK {
		t.Fatal(e)
	}
	tab.Publish(orphan, resources(1))
	tab.Exit(parent, 0)
	s, e = tab.Get(orphan)
	if e != OK || s.Parent != (Handle{}) || s.State != Runnable {
		t.Fatal(s, e)
	}
	tab.Reap(parent)
	tab.Pick()
	tab.Exit(orphan, 7)
	tab.Reap(orphan)
	if tab.Stats().Free != MaxProcs {
		t.Fatal(tab.Stats())
	}
}

func TestFamilyErrorsAndZeroAllocation(t *testing.T) {
	var tab Table
	p := create(t, &tab, 0)
	unrelated := create(t, &tab, 1)
	tab.Pick()
	for _, h := range []Handle{{}, {MaxProcs, 1}} {
		before := tab
		if _, e := tab.AllocChild(h); e != StaleHandle {
			t.Fatal(e)
		}
		if _, e := tab.WaitChild(h); e != StaleHandle {
			t.Fatal(e)
		}
		if _, _, e := tab.ReapChild(h, p); e != StaleHandle {
			t.Fatal(e)
		}
		if tab != before {
			t.Fatal("invalid parent mutated table")
		}
	}
	if _, _, e := tab.ReapChild(p, unrelated); e != NotChild {
		t.Fatal(e)
	}
	if n := testing.AllocsPerRun(100, func() {
		h, e := tab.AllocChild(p)
		if e != OK {
			panic(e)
		}
		tab.WaitChild(p)
		tab.Abort(h)
	}); n != 0 {
		t.Fatal(n)
	}
	for {
		_, e := tab.AllocChild(p)
		if e == Full {
			break
		}
		if e != OK {
			t.Fatal(e)
		}
	}
	before := tab
	if _, e := tab.AllocChild(p); e != Full || tab != before {
		t.Fatal(e)
	}
}
