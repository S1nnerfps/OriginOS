package fs

import (
	"bytes"
	"originos/internal/diskfs"
	"testing"
)

func TestOpenUnlinkLastCloseAndCrashReclaim(t *testing.T) {
	for _, reboot := range []bool{false, true} {
		t.Run(map[bool]string{false: "close", true: "reboot"}[reboot], func(t *testing.T) {
			d, s, v := emptyWritable(t)
			before := usedBlocks(d, s)
			id, e := v.Create("/held")
			if e != OK {
				t.Fatal(e)
			}
			payload := bytes.Repeat([]byte{0x7b}, 4096)
			for i := 0; i < 13; i++ {
				if _, e = v.WriteAt(id, uint64(i*4096), payload); e != OK {
					t.Fatal(e)
				}
			}
			if e = v.UnlinkOpen("/held"); e != OK {
				t.Fatal(e)
			}
			if _, e = v.Lookup("/held"); e != NotFound {
				t.Fatal("name still visible", e)
			}
			n, e := v.Stat(id)
			if e != OK || n.Links != 0 {
				t.Fatal("retained inode", e)
			}
			var buffer [4096]byte
			if n, e := v.ReadAt(id, 12*4096, buffer[:]); e != OK || n != 4096 || !bytes.Equal(buffer[:], payload) {
				t.Fatal("open data lost", e)
			}
			other, e := v.Create("/held")
			if e != OK || other == id {
				t.Fatal("reused live inode", e)
			}
			if e = v.Unlink("/held"); e != OK {
				t.Fatal(e)
			}
			if reboot {
				d.reboot()
				v = new(Volume)
				if e = v.MountReadWrite(d, uint64(s.Blocks)*8); e != OK {
					t.Fatal(e)
				}
			} else if e = v.Reclaim(id); e != OK {
				t.Fatal(e)
			}
			if _, e = v.Stat(id); e != NotFound || usedBlocks(d, s) != before {
				t.Fatal("orphan not reclaimed", e)
			}
			if e = v.Reclaim(1); e != InvalidArgument {
				t.Fatal("root reclaim", e)
			}
		})
	}
}
func TestOrphanRecoveryAtEveryCommitBoundary(t *testing.T) {
	for cut := 1; cut <= 4; cut++ {
		d, s, v := emptyWritable(t)
		id, e := v.Create("/pending")
		if e != OK {
			t.Fatal(e)
		}
		if _, e = v.WriteAt(id, 0, []byte("persist")); e != OK {
			t.Fatal(e)
		}
		d.flushes = 0
		d.cut = cut
		v.UnlinkOpen("/pending")
		d.reboot()
		v = new(Volume)
		if e = v.MountReadWrite(d, uint64(s.Blocks)*8); e != OK {
			t.Fatalf("cut %d mount %d", cut, e)
		}
		_, e = v.Lookup("/pending")
		if cut == 1 {
			if e != OK {
				t.Fatal("precommit lost name", e)
			}
		} else if e != NotFound {
			t.Fatal("committed name remains", e)
		}
		node, e := v.Stat(id)
		if cut > 1 && e != NotFound {
			t.Fatal("orphan survived recovery", node, e)
		}
	}
}
func TestOpenDirectoryUnlink(t *testing.T) {
	_, _, v := emptyWritable(t)
	id, e := v.Mkdir("/dir")
	if e != OK {
		t.Fatal(e)
	}
	if e = v.UnlinkOpen("/dir"); e != OK {
		t.Fatal(e)
	}
	node, e := v.Stat(id)
	if e != OK || node.Type != diskfs.TypeDirectory || node.Links != 0 {
		t.Fatal(node, e)
	}
	if e = v.Reclaim(id); e != OK {
		t.Fatal(e)
	}
}
