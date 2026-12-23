// Package proc implements a fixed-capacity, single-hart process state machine.
// It allocates no memory and performs no CPU context switch. Callers serialize
// all operations, including accesses through borrowed frame/context pointers.
package proc

import "originos/internal/mm"

const MaxProcs = 16

type Error uint8

const (
	OK Error = iota
	Full
	IDsExhausted
	StaleHandle
	WrongState
	Busy
	NoRunnable
	InvalidResources
	ResourceConflict
	InvalidChannel
	NoChildren
	WouldBlock
	NotChild
)

type State uint8

const (
	Free State = iota
	Embryo
	Runnable
	Running
	Zombie
	Sleeping
)

// Handle uses a never-recycled PID to reject stale references after slot reuse.
// PID zero is invalid. Slot is exported for integration with fixed arrays.
type Handle struct {
	Slot uint16
	PID  uint64
}

// TrapFrame matches the existing 36-word trap layout. It is an internal RV64
// contract, not an exported syscall ABI; assembly offsets need separate checks.
type TrapFrame struct {
	X                        [32]uint64
	EPC, Status, Cause, TVal uint64
}

// Context is the RV64 callee-saved register set for a future switch routine.
// It is not itself a working switch mechanism or a TinyGo ABI guarantee.
type Context struct {
	RA, SP uint64
	S      [12]uint64
}

type Resources struct {
	RootPA                           uint64
	KernelStackBase, KernelStackSize uint64 // mapped VA range, excluding guard
}

type Snapshot struct {
	Handle    Handle
	State     State
	Resources Resources
	ExitCode  int64
	Channel   uint64
	Parent    Handle
}

type entry struct {
	pid       uint64
	state     State
	resources Resources
	exitCode  int64
	channel   uint64
	parent    Handle
	frame     TrapFrame
	context   Context
}

// Table's zero value is ready. Do not copy or reset a live Table: handles and
// borrowed pointers are tied to its identity. PIDs stop at uint64 max.
type Table struct {
	entries   [MaxProcs]entry
	lastPID   uint64
	cursor    uint16
	current   Handle
	reaper    Handle
	owedRound bool
}

func (t *Table) lookup(h Handle) (*entry, Error) {
	if h.PID == 0 || h.Slot >= MaxProcs {
		return nil, StaleHandle
	}
	e := &t.entries[h.Slot]
	if e.state == Free || e.pid != h.PID {
		return nil, StaleHandle
	}
	return e, OK
}

// Alloc reserves an invisible Embryo. The caller allocates/zeros pages, builds
// mappings and initializes its Frame/Context, then calls Publish or Abort.
func (t *Table) Alloc() (Handle, Error) {
	if t.lastPID == ^uint64(0) {
		return Handle{}, IDsExhausted
	}
	for i := range t.entries {
		if t.entries[i].state == Free {
			t.lastPID++
			t.entries[i] = entry{pid: t.lastPID, state: Embryo}
			return Handle{uint16(i), t.lastPID}, OK
		}
	}
	return Handle{}, Full
}

func (t *Table) Get(h Handle) (Snapshot, Error) {
	e, status := t.lookup(h)
	if status != OK {
		return Snapshot{}, status
	}
	return Snapshot{h, e.state, e.resources, e.exitCode, e.channel, e.parent}, OK
}

// AllocChild reserves an unpublished child of the current Running process.
// It copies no resources or frame; failure/Abort cannot leave a published child.
func (t *Table) AllocChild(parent Handle) (Handle, Error) {
	p, status := t.lookup(parent)
	if status != OK {
		return Handle{}, status
	}
	if p.state != Running || t.current != parent {
		return Handle{}, WrongState
	}
	h, status := t.Alloc()
	if status != OK {
		return Handle{}, status
	}
	t.entries[h.Slot].parent = parent
	return h, OK
}

// Frame and Context return short-lived borrows, valid only under the caller's
// serialization and until the next state transition. Never retain after reuse.
// Only an Embryo or the currently Running process may be mutated.
func (t *Table) Frame(h Handle) (*TrapFrame, Error) {
	e, status := t.lookup(h)
	if status != OK {
		return nil, status
	}
	if e.state != Embryo && e.state != Running {
		return nil, WrongState
	}
	return &e.frame, OK
}
func (t *Table) Context(h Handle) (*Context, Error) {
	e, status := t.lookup(h)
	if status != OK {
		return nil, status
	}
	if e.state != Embryo && e.state != Running {
		return nil, WrongState
	}
	return &e.context, OK
}

func validResources(r Resources) bool {
	if r.RootPA%mm.PageSize != 0 || r.RootPA&^mm.PTEPhysicalMask != 0 || r.KernelStackBase%mm.PageSize != 0 || r.KernelStackSize < mm.PageSize || r.KernelStackSize%mm.PageSize != 0 {
		return false
	}
	if r.KernelStackSize > ^uint64(0)-r.KernelStackBase {
		return false
	}
	top := r.KernelStackBase + r.KernelStackSize
	return mm.Canonical(r.KernelStackBase) && mm.Canonical(top) && r.KernelStackBase>>38 == top>>38
}

// Publish transfers resource bookkeeping to the table, not physical ownership
// to an allocator. No two published entries may share a root or kernel stack.
// Actual mappings, zeroing, entry PC/SP and physical ownership are caller duties.
// Failure leaves the Embryo untouched, and resources remain caller-owned.
func (t *Table) Publish(h Handle, r Resources) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Embryo {
		return WrongState
	}
	if status = t.checkResources(h, r); status != OK {
		return status
	}
	e.resources = r
	e.state = Runnable
	return OK
}

func (t *Table) checkResources(h Handle, r Resources) Error {
	if !validResources(r) {
		return InvalidResources
	}
	for i := range t.entries {
		other := &t.entries[i]
		if uint16(i) == h.Slot || other.state == Free || other.state == Embryo {
			continue
		}
		q := other.resources
		if r.RootPA == q.RootPA || r.KernelStackBase < q.KernelStackBase+q.KernelStackSize && q.KernelStackBase < r.KernelStackBase+r.KernelStackSize {
			return ResourceConflict
		}
	}
	return OK
}

// ReplaceResources commits a prepared exec image for the current Running
// process on the scheduler stack. Identity/state/frame are preserved. The
// caller installs the new frame, then releases the returned inactive resources.
// A failure changes nothing; this method does not allocate or switch SATP.
func (t *Table) ReplaceResources(h Handle, r Resources) (Resources, Error) {
	e, status := t.lookup(h)
	if status != OK {
		return Resources{}, status
	}
	if e.state != Running || t.current != h {
		return Resources{}, WrongState
	}
	if status = t.checkResources(h, r); status != OK {
		return Resources{}, status
	}
	old := e.resources
	e.resources = r
	return old, OK
}

// Abort only discards an unpublished Embryo. The caller frees any pages it had
// prepared externally; Publish never succeeded, so the table owns no resources.
func (t *Table) Abort(h Handle) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Embryo {
		return WrongState
	}
	*e = entry{}
	return OK
}

// Pick marks the next runnable slot Running in round-robin order. It returns
// Busy while a process remains Running, including when no other is runnable.
// A successful Pick does not install SATP, restore registers, or execute code.
func (t *Table) Pick() (Handle, Error) {
	if t.current.PID != 0 {
		return Handle{}, Busy
	}
	for k := 0; k < MaxProcs; k++ {
		i := (int(t.cursor) + k) % MaxProcs
		e := &t.entries[i]
		if e.state != Runnable {
			continue
		}
		e.state = Running
		t.current = Handle{uint16(i), e.pid}
		t.cursor = uint16((i + 1) % MaxProcs)
		t.owedRound = false
		return t.current, OK
	}
	return Handle{}, NoRunnable
}

func (t *Table) Current() (Handle, bool) { return t.current, t.current.PID != 0 }

// SetReaper designates a published live init process to adopt children whose
// parent exits. It does not alter existing parent relationships or wake any
// process. The caller handles waking init when adopted zombies become waitable.
func (t *Table) SetReaper(h Handle) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Runnable && e.state != Running && e.state != Sleeping {
		return WrongState
	}
	t.reaper = h
	return OK
}

// Reaper returns the designated init, or the zero handle for kernel adoption.
// Exiting init automatically clears the designation before adopting children.
func (t *Table) Reaper() Handle { return t.reaper }

// Yield and Exit must be performed on a scheduler stack after saving the user
// trap frame/kernel continuation. The prior Context borrow ends at transition.
func (t *Table) Yield(h Handle) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Running || t.current != h {
		return WrongState
	}
	e.state = Runnable
	t.current = Handle{}
	return OK
}
func (t *Table) Exit(h Handle, code int64) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Running || t.current != h {
		return WrongState
	}
	e.state = Zombie
	e.exitCode = code
	t.current = Handle{}
	if t.reaper == h {
		t.reaper = Handle{}
	}
	// Published children, including zombies, become waitable by init. With no
	// init, the kernel adopts them. Never make init its own parent. Resources
	// remain owned until exit/reap and no scheduler wake is performed here.
	for i := range t.entries {
		if t.entries[i].state != Free && t.entries[i].parent == h {
			adopter := t.reaper
			if adopter == (Handle{uint16(i), t.entries[i].pid}) {
				adopter = Handle{}
			}
			t.entries[i].parent = adopter
		}
	}
	return OK
}

// WaitChild inspects without reaping, so status copyout can fail safely. The
// caller checks this predicate and Sleep under the same serialization used by
// child Exit/Wake. WouldBlock means children exist but none is Zombie.
func (t *Table) WaitChild(parent Handle) (Snapshot, Error) {
	p, status := t.lookup(parent)
	if status != OK {
		return Snapshot{}, status
	}
	if p.state != Running || t.current != parent {
		return Snapshot{}, WrongState
	}
	found := false
	for i := range t.entries {
		e := &t.entries[i]
		if e.state == Free || e.parent != parent {
			continue
		}
		found = true
		if e.state == Zombie {
			return t.Get(Handle{uint16(i), e.pid})
		}
	}
	if found {
		return Snapshot{}, WouldBlock
	}
	return Snapshot{}, NoChildren
}

// ReapChild authorizes the current parent and removes a waited-for Zombie.
// Kernel-only Reap remains available for orphan/system process cleanup.
func (t *Table) ReapChild(parent, child Handle) (Resources, int64, Error) {
	p, status := t.lookup(parent)
	if status != OK {
		return Resources{}, 0, status
	}
	if p.state != Running || t.current != parent {
		return Resources{}, 0, WrongState
	}
	c, status := t.lookup(child)
	if status != OK {
		return Resources{}, 0, status
	}
	if c.parent != parent {
		return Resources{}, 0, NotChild
	}
	return t.Reap(child)
}

// Sleep must run on the scheduler stack, under the same serialization as the
// condition check and Wake. It has no pending-event memory: callers recheck
// their predicate before sleeping to avoid a Wake-before-Sleep lost wakeup.
// Channels are nonzero kernel-owned identities, not user-supplied pointers.
func (t *Table) Sleep(h Handle, channel uint64) Error {
	e, status := t.lookup(h)
	if status != OK {
		return status
	}
	if e.state != Running || t.current != h {
		return WrongState
	}
	if channel == 0 {
		return InvalidChannel
	}
	e.state = Sleeping
	e.channel = channel
	t.current = Handle{}
	return OK
}

// Wake makes every process asleep on channel runnable, clearing the channel.
// It does not preempt the current process or wake another channel's waiters.
func (t *Table) Wake(channel uint64) (uint16, Error) {
	if channel == 0 {
		return 0, InvalidChannel
	}
	var n uint16
	for i := range t.entries {
		e := &t.entries[i]
		if e.state == Sleeping && e.channel == channel {
			e.state = Runnable
			e.channel = 0
			n++
		}
	}
	return n, OK
}

// Reap removes a Zombie and returns resources and status once. Call it only
// after switching off the victim's kernel stack and removing CPU/TLB references.
// The caller then releases its owned page tables, user pages and kernel stack.
// This is scheduler cleanup, not Unix parent/child wait semantics.
func (t *Table) Reap(h Handle) (Resources, int64, Error) {
	e, status := t.lookup(h)
	if status != OK {
		return Resources{}, 0, status
	}
	if e.state != Zombie {
		return Resources{}, 0, WrongState
	}
	r, code := e.resources, e.exitCode
	*e = entry{}
	return r, code, OK
}

type Stats struct{ Free, Embryo, Runnable, Running, Zombie, Sleeping uint16 }

func (t *Table) Stats() Stats {
	var s Stats
	for i := range t.entries {
		switch t.entries[i].state {
		case Free:
			s.Free++
		case Embryo:
			s.Embryo++
		case Runnable:
			s.Runnable++
		case Running:
			s.Running++
		case Zombie:
			s.Zombie++
		case Sleeping:
			s.Sleeping++
		}
	}
	return s
}
