package fsimage

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"originos/internal/diskfs"
	"originos/internal/fs"
)

func source(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if e := os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func geometry(t *testing.T, inodes uint32) diskfs.Super {
	t.Helper()
	s, e := diskfs.Layout(1024, inodes, 33)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	return s
}
func TestBuildVerifyDeterministicAndCorruption(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 13*4096+17)
	for i := range data {
		data[i] = byte(i*37 + 11)
	}
	entries := []Entry{{"/bin/nested/program", source(t, dir, "program", data)}, {"/empty", source(t, dir, "empty", nil)}}
	a, b := filepath.Join(dir, "a.img"), filepath.Join(dir, "b.img")
	manifest, e := Build(a, geometry(t, 128), entries)
	if e != nil {
		t.Fatal(e)
	}
	if len(manifest) != 2 || manifest[0].Path != "/bin/nested/program" || manifest[0].Size != len(data) {
		t.Fatal(manifest)
	}
	if _, e = Verify(a, entries); e != nil {
		t.Fatal(e)
	}
	if _, e = Build(b, geometry(t, 128), []Entry{entries[1], entries[0]}); e != nil {
		t.Fatal(e)
	}
	first, e := os.ReadFile(a)
	if e != nil {
		t.Fatal(e)
	}
	second, e := os.ReadFile(b)
	if e != nil {
		t.Fatal(e)
	}
	if sha256.Sum256(first) != sha256.Sum256(second) {
		t.Fatal("import ordering changed image bytes")
	}
	file, e := os.OpenFile(a, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	v := new(fs.Volume)
	if s := v.Mount(&disk{file}, uint64(len(first)/512)); s != fs.OK {
		t.Fatal(s)
	}
	id, s := v.Lookup(entries[0].Path)
	if s != fs.OK {
		t.Fatal(s)
	}
	inode, s := v.Stat(id)
	if s != fs.OK {
		t.Fatal(s)
	}
	if _, e = file.WriteAt([]byte{data[0] ^ 255}, int64(inode.Addresses[0])*4096); e != nil {
		t.Fatal(e)
	}
	if e = file.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = Verify(a, entries); e == nil {
		t.Fatal("corrupt payload accepted")
	}
}
func TestRefusesExistingAndCleansPartialImage(t *testing.T) {
	dir := t.TempDir()
	src := source(t, dir, "src", []byte("payload"))
	image := source(t, dir, "existing", []byte("keep"))
	if _, e := Build(image, geometry(t, 128), []Entry{{"/file", src}}); e == nil {
		t.Fatal("overwrote existing output")
	}
	got, e := os.ReadFile(image)
	if e != nil || !bytes.Equal(got, []byte("keep")) {
		t.Fatal("existing output changed", e)
	}
	image = filepath.Join(dir, "partial.img")
	if _, e := Build(image, geometry(t, 2), []Entry{{"/parent/file", src}}); e == nil {
		t.Fatal("expected inode exhaustion")
	}
	if _, e := os.Stat(image); !os.IsNotExist(e) {
		t.Fatal("failed build left partial image", e)
	}
}
func TestInputValidationBeforeOutput(t *testing.T) {
	dir := t.TempDir()
	src := source(t, dir, "src", nil)
	bad := [][]Entry{
		{{"relative", src}}, {{"/a/../b", src}}, {{"//a", src}}, {{"/a/", src}}, {{"/", src}}, {{"/a\x00b", src}},
		{{"/abcdefghijklmnopqrstuvwxyz12", src}}, {{"/a", src}, {"/a", src}}, {{"/a/b", src}, {"/a", src}},
		{{"/missing", filepath.Join(dir, "missing")}}, {{"/directory", dir}},
	}
	large := filepath.Join(dir, "large")
	f, e := os.Create(large)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(int64(diskfs.MaxFileSize) + 1); e != nil {
		t.Fatal(e)
	}
	f.Close()
	bad = append(bad, []Entry{{"/large", large}})
	for _, entries := range bad {
		t.Run(entries[0].Path, func(t *testing.T) {
			image := filepath.Join(dir, "absent.img")
			if _, e := Build(image, geometry(t, 128), entries); e == nil {
				t.Fatal("bad input accepted")
			}
			if _, e := os.Stat(image); !os.IsNotExist(e) {
				t.Fatal("output created before validation", e)
			}
		})
	}
}
