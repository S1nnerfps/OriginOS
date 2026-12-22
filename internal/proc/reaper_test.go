package proc

import "testing"

func runAs(t *testing.T, tab *Table, want Handle) {
	t.Helper()
	if h, ok := tab.Current(); ok {
		if h == want {
			return
		}
		if e := tab.Yield(h); e != OK {
			t.Fatal(e)
		}
	}
	for i := 0; i < MaxProcs; i++ {
		h, e := tab.Pick()
		if e != OK {
			t.Fatal(e)
		}
		if h == want {
			return
		}
		if e = tab.Yield(h); e != OK {
			t.Fatal(e)
		}
	}
	t.Fatal("process not runnable", want)
}
func childOf(t *testing.T, tab *Table, parent Handle, index int) Handle {
	t.Helper()
	runAs(t, tab, parent)
	h, e := tab.AllocChild(parent)
	if e != OK {
		t.Fatal(e)
	}
	if e = tab.Publish(h, resources(index)); e != OK {
		t.Fatal(e)
	}
	return h
}

func TestInitAdoptsLiveAndZombieChildren(t *testing.T) {
	var tab Table
	init, parent := create(t, &tab, 0), create(t, &tab, 1)
	if e := tab.SetReaper(init); e != OK || tab.Reaper() != init {
		t.Fatal(e, tab.Reaper())
	}
	live := childOf(t, &tab, parent, 2)
	zombie := childOf(t, &tab, parent, 3)
	runAs(t, &tab, zombie)
	if e := tab.Exit(zombie, 42); e != OK {
		t.Fatal(e)
	}
	runAs(t, &tab, parent)
	if e := tab.Exit(parent, 5); e != OK {
		t.Fatal(e)
	}
	for _, h := range []Handle{live, zombie} {
		s, e := tab.Get(h)
		if e != OK || s.Parent != init {
			t.Fatal(s, e)
		}
	}
	s, e := tab.Get(live)
	if e != OK || s.State != Runnable || s.Resources != resources(2) {
		t.Fatal(s, e)
	}
	runAs(t, &tab, init)
	s, e = tab.WaitChild(init)
	if e != OK || s.Handle != zombie || s.ExitCode != 42 {
		t.Fatal(s, e)
	}
	r, code, e := tab.ReapChild(init, zombie)
	if e != OK || r != resources(3) || code != 42 {
		t.Fatal(r, code, e)
	}
	if _, e = tab.WaitChild(init); e != WouldBlock {
		t.Fatal(e)
	}
	runAs(t, &tab, live)
	if e = tab.Exit(live, 7); e != OK {
		t.Fatal(e)
	}
	runAs(t, &tab, init)
	if _, code, e = tab.ReapChild(init, live); e != OK || code != 7 {
		t.Fatal(code, e)
	}
	if _, e = tab.WaitChild(init); e != NoChildren {
		t.Fatal(e)
	}
}

func TestInitExitFallsBackToKernelAndClearsReaper(t *testing.T) {
	var tab Table
	init := create(t, &tab, 0)
	live := childOf(t, &tab, init, 1)
	zombie := childOf(t, &tab, init, 2)
	if e := tab.SetReaper(init); e != OK {
		t.Fatal(e)
	}
	runAs(t, &tab, zombie)
	if e := tab.Exit(zombie, 42); e != OK {
		t.Fatal(e)
	}
	runAs(t, &tab, init)
	if e := tab.Exit(init, 0); e != OK || tab.Reaper() != (Handle{}) {
		t.Fatal(e, tab.Reaper())
	}
	for _, h := range []Handle{live, zombie} {
		s, e := tab.Get(h)
		if e != OK || s.Parent != (Handle{}) {
			t.Fatal(s, e)
		}
	}
	if _, code, e := tab.Reap(zombie); e != OK || code != 42 {
		t.Fatal(code, e)
	}
	if _, _, e := tab.Reap(init); e != OK {
		t.Fatal(e)
	}
	runAs(t, &tab, live)
	if e := tab.Exit(live, 0); e != OK {
		t.Fatal(e)
	}
	tab.Reap(live)
	if tab.Stats().Free != MaxProcs {
		t.Fatal(tab.Stats())
	}
}

func TestInitCannotAdoptItself(t *testing.T) {
	var tab Table
	parent := create(t, &tab, 0)
	init := childOf(t, &tab, parent, 1)
	if e := tab.SetReaper(init); e != OK {
		t.Fatal(e)
	}
	if e := tab.Exit(parent, 0); e != OK {
		t.Fatal(e)
	}
	s, e := tab.Get(init)
	if e != OK || s.Parent != (Handle{}) || tab.Reaper() != init {
		t.Fatal(s, e)
	}
}

func TestReaperValidationAndStates(t *testing.T) {
	var tab Table
	if tab.Reaper() != (Handle{}) {
		t.Fatal(tab.Reaper())
	}
	h, e := tab.Alloc()
	if e != OK {
		t.Fatal(e)
	}
	for _, bad := range []Handle{{}, {MaxProcs, 1}, {h.Slot, h.PID + 1}} {
		before := tab
		if e = tab.SetReaper(bad); e != StaleHandle || tab != before {
			t.Fatal(e)
		}
	}
	before := tab
	if e = tab.SetReaper(h); e != WrongState || tab != before {
		t.Fatal(e)
	}
	if e = tab.Publish(h, resources(0)); e != OK {
		t.Fatal(e)
	}
	if e = tab.SetReaper(h); e != OK {
		t.Fatal("runnable", e)
	}
	runAs(t, &tab, h)
	if e = tab.SetReaper(h); e != OK {
		t.Fatal("running", e)
	}
	if e = tab.Sleep(h, 1); e != OK {
		t.Fatal(e)
	}
	if e = tab.SetReaper(h); e != OK {
		t.Fatal("sleeping", e)
	}
	tab.Wake(1)
	runAs(t, &tab, h)
	tab.Exit(h, 0)
	before = tab
	if e = tab.SetReaper(h); e != WrongState || tab != before {
		t.Fatal("zombie", e)
	}
	tab.Reap(h)
	before = tab
	if e = tab.SetReaper(h); e != StaleHandle || tab != before {
		t.Fatal("reaped", e)
	}
}

func TestReaperZeroAllocations(t *testing.T) {
	var tab Table
	if n := testing.AllocsPerRun(100, func() {
		tab = Table{}
		init, e := tab.Alloc()
		if e != OK {
			panic(e)
		}
		if e = tab.Publish(init, resources(0)); e != OK {
			panic(e)
		}
		if e = tab.SetReaper(init); e != OK {
			panic(e)
		}
		parent, e := tab.Alloc()
		if e != OK {
			panic(e)
		}
		if e = tab.Publish(parent, resources(1)); e != OK {
			panic(e)
		}
		tab.Pick()
		tab.Sleep(init, 1)
		tab.Pick()
		child, e := tab.AllocChild(parent)
		if e != OK {
			panic(e)
		}
		if e = tab.Publish(child, resources(2)); e != OK {
			panic(e)
		}
		if e = tab.Exit(parent, 0); e != OK {
			panic(e)
		}
		s, e := tab.Get(child)
		if e != OK || s.Parent != init {
			panic("adoption")
		}
		tab.Pick()
		tab.Exit(child, 42)
		tab.Wake(1)
		tab.Pick()
		if _, e = tab.WaitChild(init); e != OK {
			panic(e)
		}
		if _, _, e = tab.ReapChild(init, child); e != OK {
			panic(e)
		}
		tab.Exit(init, 0)
	}); n != 0 {
		t.Fatal(n)
	}
}
