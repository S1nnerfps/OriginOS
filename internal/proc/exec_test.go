package proc

import "testing"

func TestReplaceResources(t *testing.T) {
	var tab Table
	a, b := create(t, &tab, 0), create(t, &tab, 1)
	before := tab
	if _, e := tab.ReplaceResources(a, resources(2)); e != WrongState || tab != before {
		t.Fatal(e)
	}
	if _, e := tab.ReplaceResources(Handle{}, resources(2)); e != StaleHandle || tab != before {
		t.Fatal(e)
	}
	h, e := tab.Pick()
	if e != OK || h != a {
		t.Fatal(h, e)
	}
	frame, _ := tab.Frame(a)
	frame.EPC = 99
	for _, bad := range []Resources{{}, resources(1)} {
		before = tab
		if _, e := tab.ReplaceResources(a, bad); e == OK || tab != before {
			t.Fatal("failed exec changed state", e)
		}
	}
	old, e := tab.ReplaceResources(a, Resources{RootPA: 0x9000, KernelStackBase: resources(0).KernelStackBase, KernelStackSize: 4096})
	if e != OK || old != resources(0) {
		t.Fatal(old, e)
	}
	s, e := tab.Get(a)
	if e != OK || s.Handle != a || s.State != Running || s.Resources.RootPA != 0x9000 || frame.EPC != 99 {
		t.Fatal(s, e)
	}
	if cur, ok := tab.Current(); !ok || cur != a {
		t.Fatal(cur, ok)
	}
	if n := testing.AllocsPerRun(100, func() {
		if _, e := tab.ReplaceResources(a, s.Resources); e != OK {
			panic(e)
		}
	}); n != 0 {
		t.Fatal(n)
	}
	// The old root is available to a later exec; the replacement remains reserved.
	tab.Yield(a)
	tab.Pick()
	if _, e := tab.ReplaceResources(b, s.Resources); e != ResourceConflict {
		t.Fatal(e)
	}
}
