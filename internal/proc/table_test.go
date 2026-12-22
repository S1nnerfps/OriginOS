package proc

import (
	"testing"
	"unsafe"
)

func resources(i int) Resources {
	return Resources{uint64(i+1) * 4096, 0x80000000 + uint64(i)*8192, 4096}
}
func create(t *testing.T, tab *Table, i int) Handle {
	t.Helper()
	h, e := tab.Alloc()
	if e != OK {
		t.Fatal(e)
	}
	if e = tab.Publish(h, resources(i)); e != OK {
		t.Fatal(e)
	}
	return h
}
func TestCooperativeLifecycle(t *testing.T) {
	var tab Table
	a, b := create(t, &tab, 0), create(t, &tab, 1)
	if s := tab.Stats(); s != (Stats{Free: 14, Runnable: 2}) {
		t.Fatal(s)
	}
	for i := 0; i < 20; i++ {
		want := a
		if i%2 == 1 {
			want = b
		}
		h, e := tab.Pick()
		if e != OK || h != want {
			t.Fatal(i, h, e)
		}
		if current, ok := tab.Current(); !ok || current != h {
			t.Fatal(current, ok)
		}
		if _, e = tab.Pick(); e != Busy {
			t.Fatal(e)
		}
		frame, e := tab.Frame(h)
		if e != OK {
			t.Fatal(e)
		}
		frame.X[10]++
		ctx, e := tab.Context(h)
		if e != OK {
			t.Fatal(e)
		}
		ctx.S[0]++
		if e = tab.Yield(h); e != OK {
			t.Fatal(e)
		}
	}
	for _, want := range []Handle{a, b} {
		h, e := tab.Pick()
		if e != OK || h != want {
			t.Fatal(h, e)
		}
		frame, _ := tab.Frame(h)
		ctx, _ := tab.Context(h)
		if frame.X[10] != 10 || ctx.S[0] != 10 {
			t.Fatal("saved state lost")
		}
		if e = tab.Exit(h, -42); e != OK {
			t.Fatal(e)
		}
		info, e := tab.Get(h)
		if e != OK || info.State != Zombie || info.ExitCode != -42 {
			t.Fatal(info, e)
		}
		if current, ok := tab.Current(); ok || current != (Handle{}) {
			t.Fatal(current, ok)
		}
	}
	if _, e := tab.Pick(); e != NoRunnable {
		t.Fatal(e)
	}
	for i, h := range []Handle{a, b} {
		r, code, e := tab.Reap(h)
		if e != OK || code != -42 || r != resources(i) {
			t.Fatal(r, code, e)
		}
		if _, _, e = tab.Reap(h); e != StaleHandle {
			t.Fatal(e)
		}
	}
	if s := tab.Stats(); s != (Stats{Free: MaxProcs}) {
		t.Fatal(s)
	}
}

func TestCapacityReuseAndStaleHandles(t *testing.T) {
	var tab Table
	var handles [MaxProcs]Handle
	for i := range handles {
		h, e := tab.Alloc()
		if e != OK || h.PID != uint64(i+1) {
			t.Fatal(h, e)
		}
		handles[i] = h
	}
	if _, e := tab.Alloc(); e != Full {
		t.Fatal(e)
	}
	if _, e := tab.Pick(); e != NoRunnable {
		t.Fatal("embryos scheduled", e)
	}
	old := handles[3]
	f, _ := tab.Frame(old)
	f.EPC = 99
	c, _ := tab.Context(old)
	c.RA = 88
	if e := tab.Abort(old); e != OK {
		t.Fatal(e)
	}
	fresh, e := tab.Alloc()
	if e != OK || fresh.Slot != old.Slot || fresh.PID == old.PID {
		t.Fatal(fresh, e)
	}
	f, _ = tab.Frame(fresh)
	c, _ = tab.Context(fresh)
	if *f != (TrapFrame{}) || *c != (Context{}) {
		t.Fatal("reused state not cleared")
	}
	for _, h := range []Handle{old, {}, {MaxProcs, 1}, {fresh.Slot, fresh.PID + 1}} {
		if _, e := tab.Get(h); e != StaleHandle {
			t.Fatal(h, e)
		}
		if _, e := tab.Frame(h); e != StaleHandle {
			t.Fatal(e)
		}
		if _, e := tab.Context(h); e != StaleHandle {
			t.Fatal(e)
		}
		if e := tab.Publish(h, resources(0)); e != StaleHandle {
			t.Fatal(e)
		}
		if e := tab.Abort(h); e != StaleHandle {
			t.Fatal(e)
		}
		if e := tab.Yield(h); e != StaleHandle {
			t.Fatal(e)
		}
		if e := tab.Exit(h, 0); e != StaleHandle {
			t.Fatal(e)
		}
		if _, _, e := tab.Reap(h); e != StaleHandle {
			t.Fatal(e)
		}
	}
}

func TestWrongStateIsUnchanged(t *testing.T) {
	var tab Table
	h, _ := tab.Alloc()
	for _, state := range []State{Embryo, Runnable, Running, Zombie} {
		before := tab
		if state != Embryo {
			if e := tab.Abort(h); e != WrongState {
				t.Fatal(state, e)
			}
			if e := tab.Publish(h, resources(0)); e != WrongState {
				t.Fatal(state, e)
			}
		}
		if state != Running {
			if e := tab.Yield(h); e != WrongState {
				t.Fatal(state, e)
			}
			if e := tab.Exit(h, 1); e != WrongState {
				t.Fatal(state, e)
			}
		}
		if state != Zombie {
			if _, _, e := tab.Reap(h); e != WrongState {
				t.Fatal(state, e)
			}
		}
		if state == Runnable || state == Zombie {
			if _, e := tab.Frame(h); e != WrongState {
				t.Fatal(e)
			}
			if _, e := tab.Context(h); e != WrongState {
				t.Fatal(e)
			}
		}
		if tab != before {
			t.Fatal("failed operation mutated state", state)
		}
		switch state {
		case Embryo:
			tab.Publish(h, resources(0))
		case Runnable:
			tab.Pick()
		case Running:
			tab.Exit(h, 0)
		}
	}
}

func TestResourceValidationAndConflict(t *testing.T) {
	var tab Table
	h, _ := tab.Alloc()
	for _, r := range []Resources{
		{}, {1, 0x80000000, 4096}, {1 << 56, 0x80000000, 4096},
		{4096, 0x80000001, 4096}, {4096, 0x80000000, 1}, {4096, 1 << 39, 4096},
		{4096, 0xfffffffffffff000, 4096}, {4096, (1 << 38) - 4096, 4096},
		{4096, 0, 0xffffffc000000000},
	} {
		before := tab
		if e := tab.Publish(h, r); e != InvalidResources {
			t.Fatal(r, e)
		}
		if tab != before {
			t.Fatal("mutation")
		}
	}
	if e := tab.Publish(h, resources(0)); e != OK {
		t.Fatal(e)
	}
	other, _ := tab.Alloc()
	for _, r := range []Resources{{4096, 0x90000000, 4096}, {8192, 0x7ffff000, 8192}, {8192, 0x80000000, 4096}} {
		before := tab
		if e := tab.Publish(other, r); e != ResourceConflict {
			t.Fatal(r, e)
		}
		if tab != before {
			t.Fatal("mutation")
		}
	}
	// Zombies retain their resource reservation until Reap.
	tab.Pick()
	tab.Exit(h, 0)
	if e := tab.Publish(other, resources(0)); e != ResourceConflict {
		t.Fatal(e)
	}
	tab.Reap(h)
	if e := tab.Publish(other, resources(0)); e != OK {
		t.Fatal(e)
	}
	// Adjacent stacks and high-half canonical mappings are valid.
	x, _ := tab.Alloc()
	if e := tab.Publish(x, Resources{8192, 0x80001000, 4096}); e != OK {
		t.Fatal(e)
	}
	y, _ := tab.Alloc()
	if e := tab.Publish(y, Resources{12288, 0xffffffc000001000, 8192}); e != OK {
		t.Fatal(e)
	}
}

func TestPIDDoesNotWrap(t *testing.T) {
	var tab Table
	tab.lastPID = ^uint64(0) - 1
	h, e := tab.Alloc()
	if e != OK || h.PID != ^uint64(0) {
		t.Fatal(h, e)
	}
	tab.Abort(h)
	before := tab
	if _, e = tab.Alloc(); e != IDsExhausted {
		t.Fatal(e)
	}
	if tab != before {
		t.Fatal("wrapped")
	}
}

func TestZeroAllocationAndLayout(t *testing.T) {
	var tab Table
	if n := testing.AllocsPerRun(100, func() {
		h, e := tab.Alloc()
		if e != OK {
			panic(e)
		}
		tab.Frame(h)
		tab.Context(h)
		tab.Publish(h, resources(0))
		tab.Get(h)
		tab.Stats()
		tab.Pick()
		tab.Current()
		tab.Yield(h)
		tab.Pick()
		tab.Exit(h, 0)
		tab.Reap(h)
	}); n != 0 {
		t.Fatal(n)
	}
	var frame TrapFrame
	var ctx Context
	if unsafe.Sizeof(frame) != 288 || unsafe.Offsetof(frame.EPC) != 256 || unsafe.Offsetof(frame.Status) != 264 || unsafe.Offsetof(frame.Cause) != 272 || unsafe.Offsetof(frame.TVal) != 280 {
		t.Fatal("trap layout")
	}
	if unsafe.Sizeof(ctx) != 112 || unsafe.Offsetof(ctx.SP) != 8 || unsafe.Offsetof(ctx.S) != 16 {
		t.Fatal("context layout")
	}
}

// A deterministic sequence repeatedly exhausts and reuses slots. Check global
// invariants after every operation rather than asserting a mirrored algorithm.
func TestStateInvariants(t *testing.T) {
	var tab Table
	var ids [MaxProcs]Handle
	seed := uint32(73421)
	for step := 0; step < 5000; step++ {
		seed = seed*1664525 + 1013904223
		i := int(seed>>16) % MaxProcs
		switch seed % 9 {
		case 0:
			h, e := tab.Alloc()
			if e == OK {
				ids[h.Slot] = h
			}
		case 1:
			tab.Publish(ids[i], resources(i))
		case 2:
			tab.Abort(ids[i])
		case 3:
			tab.Pick()
		case 4:
			tab.Yield(ids[i])
		case 5:
			tab.Exit(ids[i], int64(step))
		case 6:
			tab.Reap(ids[i])
		case 7:
			tab.Sleep(ids[i], uint64(i%3+1))
		case 8:
			tab.Wake(uint64(i%3 + 1))
		}
		s := tab.Stats()
		if int(s.Free+s.Embryo+s.Runnable+s.Running+s.Zombie+s.Sleeping) != MaxProcs || s.Running > 1 {
			t.Fatal(step, s)
		}
		h, running := tab.Current()
		if running != (s.Running == 1) {
			t.Fatal(step, h, s)
		}
		if running {
			p, e := tab.Get(h)
			if e != OK || p.State != Running {
				t.Fatal(step, p, e)
			}
		}
	}
}

func TestSleepWakeChannels(t *testing.T) {
	var tab Table
	a, b, c := create(t, &tab, 0), create(t, &tab, 1), create(t, &tab, 2)
	if n, e := tab.Wake(7); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	for _, item := range []struct {
		h       Handle
		channel uint64
	}{{a, 7}, {b, 7}, {c, 8}} {
		h, e := tab.Pick()
		if e != OK || h != item.h {
			t.Fatal(h, e)
		}
		before := tab
		if e := tab.Sleep(h, 0); e != InvalidChannel || tab != before {
			t.Fatal(e)
		}
		if e := tab.Sleep(h, item.channel); e != OK {
			t.Fatal(e)
		}
		s, e := tab.Get(h)
		if e != OK || s.State != Sleeping || s.Channel != item.channel {
			t.Fatal(s, e)
		}
		if _, ok := tab.Current(); ok {
			t.Fatal("sleeping current")
		}
		before = tab
		if _, e := tab.Frame(h); e != WrongState {
			t.Fatal(e)
		}
		if _, e := tab.Context(h); e != WrongState {
			t.Fatal(e)
		}
		if e := tab.Sleep(h, 7); e != WrongState {
			t.Fatal(e)
		}
		if e := tab.Yield(h); e != WrongState {
			t.Fatal(e)
		}
		if e := tab.Exit(h, 0); e != WrongState {
			t.Fatal(e)
		}
		if e := tab.Abort(h); e != WrongState {
			t.Fatal(e)
		}
		if _, _, e := tab.Reap(h); e != WrongState {
			t.Fatal(e)
		}
		if tab != before {
			t.Fatal("invalid operation changed sleeper")
		}
	}
	if _, e := tab.Pick(); e != NoRunnable {
		t.Fatal(e)
	}
	if s := tab.Stats(); s.Sleeping != 3 || s.Running != 0 {
		t.Fatal(s)
	}
	before := tab
	if n, e := tab.Wake(0); n != 0 || e != InvalidChannel || tab != before {
		t.Fatal(n, e)
	}
	if n, e := tab.Wake(7); n != 2 || e != OK {
		t.Fatal(n, e)
	}
	if n, e := tab.Wake(7); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	h, e := tab.Pick()
	if e != OK || h != a {
		t.Fatal(h, e)
	}
	// Waking another channel must not disturb the running process.
	if n, e := tab.Wake(8); n != 1 || e != OK {
		t.Fatal(n, e)
	}
	if current, ok := tab.Current(); !ok || current != a {
		t.Fatal(current, ok)
	}
	for _, h := range []Handle{a, b, c} {
		s, e := tab.Get(h)
		if e != OK || s.Channel != 0 {
			t.Fatal(s, e)
		}
	}
	if e := tab.Sleep(Handle{}, 7); e != StaleHandle {
		t.Fatal(e)
	}
	if e := tab.Sleep(b, 7); e != WrongState {
		t.Fatal(e)
	}
	if n := testing.AllocsPerRun(100, func() {
		tab.Sleep(a, 11)
		tab.Wake(11)
		h, e := tab.Pick()
		if e != OK {
			panic(e)
		}
		tab.Yield(h)
		for {
			h, e = tab.Pick()
			if e != OK {
				panic(e)
			}
			if h == a {
				break
			}
			tab.Yield(h)
		}
	}); n != 0 {
		t.Fatal(n)
	}
}
