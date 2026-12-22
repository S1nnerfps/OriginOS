package journal

import (
	"bytes"
	"originos/internal/diskfs"
	"testing"
)

// Sector writes are atomic. Delayed mode persists on Flush; immediate mode
// permits early persistence. Both lose all non-durable bytes at power cut.
type media struct {
	live, stable              []byte
	operations, cut           int
	after, immediate, offline bool
}

func (m *media) before() bool {
	if m.offline {
		return false
	}
	m.operations++
	if m.operations == m.cut && !m.after {
		m.offline = true
		return false
	}
	return true
}
func (m *media) finish() bool {
	if m.operations == m.cut && m.after {
		m.offline = true
		return false
	}
	return true
}
func (m *media) ReadSector(s uint64, b []byte) bool {
	if !m.before() || len(b) != 512 || s >= uint64(len(m.live)/512) {
		return false
	}
	copy(b, m.live[s*512:(s+1)*512])
	return m.finish()
}
func (m *media) WriteSector(s uint64, b []byte) bool {
	if !m.before() || len(b) != 512 || s >= uint64(len(m.live)/512) {
		return false
	}
	copy(m.live[s*512:(s+1)*512], b)
	if m.immediate {
		copy(m.stable[s*512:(s+1)*512], b)
	}
	return m.finish()
}
func (m *media) Flush() bool {
	if !m.before() {
		return false
	}
	copy(m.stable, m.live)
	return m.finish()
}
func (m *media) reboot() {
	*m = media{live: append([]byte(nil), m.stable...), stable: append([]byte(nil), m.stable...), immediate: m.immediate}
}
func setup(t *testing.T) (*media, diskfs.Super, []byte) {
	t.Helper()
	s, e := diskfs.Layout(128, 32, 5)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	b := make([]byte, 128*diskfs.BlockSize)
	for i := 0; i < 2; i++ {
		for n := 0; n < diskfs.BlockSize; n++ {
			b[int(s.DataStart+uint32(i))*diskfs.BlockSize+n] = byte(i + 1)
		}
	}
	return &media{live: append([]byte(nil), b...), stable: b}, s, make([]byte, 4*diskfs.BlockSize)
}
func stage(t *testing.T, l *Log, s diskfs.Super) {
	t.Helper()
	if l.Begin() != OK {
		t.Fatal("begin")
	}
	var b [diskfs.BlockSize]byte
	for i := range b {
		b[i] = 7
	}
	if l.WriteBlock(s.DataStart, b[:]) != OK {
		t.Fatal("stage1")
	}
	for i := range b {
		b[i] = 8
	}
	if l.WriteBlock(s.DataStart+1, b[:]) != OK {
		t.Fatal("stage2")
	}
	for i := range b {
		b[i] = 9
	}
	if l.WriteBlock(s.DataStart, b[:]) != OK {
		t.Fatal("coalesce")
	}
}

func TestCommitCoalescingAndNoAllocation(t *testing.T) {
	m, s, workspace := setup(t)
	var l Log
	if l.Open(m, s, workspace) != OK {
		t.Fatal("open")
	}
	stage(t, &l, s)
	if l.count != 2 {
		t.Fatal(l.count)
	}
	if l.Commit() != OK {
		t.Fatal("commit")
	}
	if !empty(m.stable[2*diskfs.BlockSize : 2*diskfs.BlockSize+512]) {
		t.Fatal("committed header not cleared")
	}
	if !bytes.Equal(m.stable[int(s.DataStart)*4096:int(s.DataStart+1)*4096], bytes.Repeat([]byte{9}, 4096)) {
		t.Fatal("last staged data not installed")
	}
	if allocations := testing.AllocsPerRun(100, func() { l.Begin(); l.WriteBlock(s.DataStart, workspace[:4096]); l.Commit() }); allocations != 0 {
		t.Fatal(allocations)
	}
}

func TestPowerCutAtEveryCommitOperation(t *testing.T) {
	// 2 payloads: 16 writes + flush + header write + flush + 16 home writes
	// + flush + empty-header write + flush = 38 device operations.
	for _, immediate := range []bool{false, true} {
		for _, after := range []bool{false, true} {
			for cut := 1; cut <= 38; cut++ {
				m, s, workspace := setup(t)
				m.immediate = immediate
				var l Log
				if l.Open(m, s, workspace) != OK {
					t.Fatal("open")
				}
				stage(t, &l, s)
				m.operations, m.cut, m.after = 0, cut, after
				if l.Commit() != IOError || l.Begin() != Poisoned || l.Abort() != Poisoned {
					t.Fatalf("failure not poisoned: %v/%v/%d", immediate, after, cut)
				}
				m.reboot()
				var recovered Log
				if e := recovered.Open(m, s, workspace); e != OK {
					t.Fatalf("recovery %v/%v/%d: %v", immediate, after, cut, e)
				}
				a := m.stable[int(s.DataStart)*4096 : int(s.DataStart+1)*4096]
				b := m.stable[int(s.DataStart+1)*4096 : int(s.DataStart+2)*4096]
				old := bytes.Equal(a, bytes.Repeat([]byte{1}, 4096)) && bytes.Equal(b, bytes.Repeat([]byte{2}, 4096))
				updated := bytes.Equal(a, bytes.Repeat([]byte{9}, 4096)) && bytes.Equal(b, bytes.Repeat([]byte{8}, 4096))
				if !old && !updated {
					t.Fatalf("mixed home blocks after cut %v/%v/%d", immediate, after, cut)
				}
				stable := append([]byte(nil), m.stable...)
				m.reboot()
				var again Log
				if again.Open(m, s, workspace) != OK || !bytes.Equal(stable, m.stable) {
					t.Fatal("recovery not idempotent")
				}
			}
		}
	}
}

func committed(t *testing.T) (*media, diskfs.Super, []byte) {
	t.Helper()
	m, s, w := setup(t)
	var l Log
	l.Open(m, s, w)
	stage(t, &l, s)
	m.operations, m.cut, m.after = 0, 19, true
	if l.Commit() != IOError {
		t.Fatal("cut at durable commit")
	}
	m.reboot()
	return m, s, w
}

func TestRejectCorruptLogBeforeInstallingAnyHome(t *testing.T) {
	for _, offset := range []int{2*4096 + 100, 3*4096 + 17, 4*4096 + 2049} {
		m, s, w := committed(t)
		m.live[offset] ^= 1
		m.stable[offset] ^= 1
		homes := append([]byte(nil), m.stable[int(s.DataStart)*4096:int(s.DataStart+2)*4096]...)
		var l Log
		if l.Open(m, s, w) != Corrupt || l.Begin() != Poisoned {
			t.Fatal("corruption accepted")
		}
		if !bytes.Equal(homes, m.stable[int(s.DataStart)*4096:int(s.DataStart+2)*4096]) {
			t.Fatal("home modified before validating all payloads")
		}
	}
}

func TestRejectChecksummedUnsafeHeaders(t *testing.T) {
	for _, mutation := range []func([]byte){
		func(b []byte) { put32(b[8:], 2) },
		func(b []byte) { put32(b[12:], 0) },
		func(b []byte) { put32(b[12:], MaxEntries+1) },
		func(b []byte) { put32(b[32:], 2) },
		func(b []byte) { put32(b[40:], get32(b[32:])) },
		func(b []byte) { b[16] = 1 },
		func(b []byte) { b[500] = 1 },
	} {
		m, s, w := committed(t)
		header := m.live[2*4096 : 2*4096+512]
		mutation(header)
		put32(header[508:], checksum(header[:508]))
		copy(m.stable[2*4096:2*4096+512], header)
		before := append([]byte(nil), m.stable[int(s.DataStart)*4096:int(s.DataStart+2)*4096]...)
		var l Log
		if l.Open(m, s, w) != Corrupt || !bytes.Equal(before, m.stable[int(s.DataStart)*4096:int(s.DataStart+2)*4096]) {
			t.Fatal("unsafe committed header accepted")
		}
	}
}

func TestPowerCutDuringRecovery(t *testing.T) {
	for cut := 1; cut <= 36; cut++ {
		m, s, w := committed(t)
		m.operations, m.cut, m.after = 0, cut, true
		var l Log
		l.Open(m, s, w)
		m.reboot()
		var retried Log
		if retried.Open(m, s, w) != OK {
			t.Fatalf("recovery retry cut %d", cut)
		}
		if m.stable[int(s.DataStart)*4096] != 9 || m.stable[int(s.DataStart+1)*4096] != 8 {
			t.Fatalf("recovery data cut %d", cut)
		}
	}
}

func TestStateCapacityTargetsAndAbort(t *testing.T) {
	var l Log
	var b [4096]byte
	if l.Begin() != NotReady || l.Commit() != NoTransaction {
		t.Fatal("zero instance")
	}
	m, s, w := setup(t)
	if l.Open(m, s, w[:100]) != InvalidArgument || l.Open(nil, s, w) != InvalidArgument {
		t.Fatal("invalid open")
	}
	if l.Open(m, s, w) != OK || l.Open(m, s, w) != InvalidArgument {
		t.Fatal("active reopen")
	}
	if l.Begin() != OK || l.Begin() != Busy {
		t.Fatal("nested transaction")
	}
	for _, target := range []uint32{0, 1, 2, s.BitmapStart - 1, s.Blocks, ^uint32(0)} {
		if l.WriteBlock(target, b[:]) != InvalidArgument {
			t.Fatal("unsafe target", target)
		}
	}
	if l.WriteBlock(s.DataStart, b[:4095]) != InvalidArgument {
		t.Fatal("short block")
	}
	for i := 0; i < l.capacity; i++ {
		if l.WriteBlock(s.DataStart+uint32(i), b[:]) != OK {
			t.Fatal("capacity")
		}
	}
	if l.WriteBlock(s.DataStart+10, b[:]) != Full || l.WriteBlock(s.DataStart, b[:]) != OK {
		t.Fatal("capacity/coalesce")
	}
	before := append([]byte(nil), m.live...)
	if l.Abort() != OK || !bytes.Equal(before, m.live) || l.Abort() != NoTransaction {
		t.Fatal("abort wrote disk")
	}
	if l.Begin() != OK || l.Commit() != OK {
		t.Fatal("empty transaction")
	}
}
