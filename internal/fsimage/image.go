//go:build !originos

// Package fsimage builds bootable-content OriginFS images using the real Volume
// implementation, rather than duplicating its on-disk mutation logic.
package fsimage

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"originos/internal/diskfs"
	"originos/internal/fs"
	"os"
	"path"
	"sort"
	"strings"
)

type Entry struct{ Path, Source string }
type ManifestEntry struct {
	Path   string
	Size   int
	SHA256 string
}
type prepared struct {
	entry Entry
	data  []byte
}
type disk struct{ file *os.File }

func (d *disk) ReadSector(sector uint64, b []byte) bool {
	n, e := d.file.ReadAt(b, int64(sector)*512)
	return n == len(b) && e == nil
}
func (d *disk) WriteSector(sector uint64, b []byte) bool {
	n, e := d.file.WriteAt(b, int64(sector)*512)
	return n == len(b) && e == nil
}
func (d *disk) Flush() bool { return d.file.Sync() == nil }

func prepare(entries []Entry) ([]prepared, error) {
	if len(entries) > 64 {
		return nil, fmt.Errorf("at most 64 image files")
	}
	files := make([]prepared, 0, len(entries))
	for _, entry := range entries {
		p := entry.Path
		if len(p) < 2 || len(p) > fs.MaxPath || p[0] != '/' || path.Clean(p) != p || strings.ContainsRune(p, 0) {
			return nil, fmt.Errorf("invalid image path %q", p)
		}
		for _, component := range strings.Split(p[1:], "/") {
			if len(component) > diskfs.MaxName {
				return nil, fmt.Errorf("name exceeds %d bytes: %s", diskfs.MaxName, p)
			}
		}
		info, e := os.Stat(entry.Source)
		if e != nil {
			return nil, e
		}
		if !info.Mode().IsRegular() || info.Size() > int64(diskfs.MaxFileSize) {
			return nil, fmt.Errorf("unsupported source: %s", entry.Source)
		}
		data, e := os.ReadFile(entry.Source)
		if e != nil {
			return nil, e
		}
		if uint64(len(data)) > diskfs.MaxFileSize {
			return nil, fmt.Errorf("source grew beyond file limit")
		}
		files = append(files, prepared{entry, data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].entry.Path < files[j].entry.Path })
	for i := range files {
		for j := 0; j < i; j++ {
			a, b := files[j].entry.Path, files[i].entry.Path
			if a == b || strings.HasPrefix(b, a+"/") {
				return nil, fmt.Errorf("duplicate or parent-file conflict: %s / %s", a, b)
			}
		}
	}
	return files, nil
}
func parents(v *fs.Volume, p string) error {
	for i := 1; i < len(p); i++ {
		if p[i] == '/' {
			prefix := p[:i]
			id, e := v.Lookup(prefix)
			if e == fs.NotFound {
				if _, e = v.Mkdir(prefix); e != fs.OK {
					return fmt.Errorf("mkdir %s: status %d", prefix, e)
				}
			} else if e != fs.OK {
				return fmt.Errorf("lookup %s: status %d", prefix, e)
			} else {
				n, e := v.Stat(id)
				if e != fs.OK || n.Type != diskfs.TypeDirectory {
					return fmt.Errorf("parent is not directory: %s", prefix)
				}
			}
		}
	}
	return nil
}
func verify(image string, files []prepared) ([]ManifestEntry, error) {
	file, e := os.Open(image)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil {
		return nil, e
	}
	if info.Size()%512 != 0 {
		return nil, fmt.Errorf("unaligned disk size")
	}
	v := new(fs.Volume)
	if e := v.Mount(&disk{file}, uint64(info.Size()/512)); e != fs.OK {
		return nil, fmt.Errorf("mount: status %d", e)
	}
	manifest := make([]ManifestEntry, 0, len(files))
	var buffer [4096]byte
	for _, f := range files {
		id, e := v.Lookup(f.entry.Path)
		if e != fs.OK {
			return nil, fmt.Errorf("lookup %s: status %d", f.entry.Path, e)
		}
		n, e := v.Stat(id)
		if e != fs.OK || n.Type != diskfs.TypeFile || n.Size != uint64(len(f.data)) {
			return nil, fmt.Errorf("file size/type differs: %s", f.entry.Path)
		}
		for off := 0; off < len(f.data); {
			count := len(f.data) - off
			if count > len(buffer) {
				count = len(buffer)
			}
			got, e := v.ReadAt(id, uint64(off), buffer[:count])
			if e != fs.OK || got != count || !bytes.Equal(buffer[:count], f.data[off:off+count]) {
				return nil, fmt.Errorf("read-back differs: %s at %d", f.entry.Path, off)
			}
			off += count
		}
		hash := sha256.Sum256(f.data)
		manifest = append(manifest, ManifestEntry{f.entry.Path, len(f.data), fmt.Sprintf("%x", hash)})
	}
	return manifest, nil
}

// Build refuses existing output, creates parents automatically, copies sources
// in canonical path order and verifies all bytes through a fresh Volume mount.
func Build(image string, s diskfs.Super, entries []Entry) (manifest []ManifestEntry, err error) {
	files, err := prepare(entries)
	if err != nil {
		return nil, err
	}
	if !s.Valid() || s.JournalBlocks < 9 || s.Blocks > fs.MaxBlocks || s.Inodes > fs.MaxInodes {
		return nil, fmt.Errorf("unsupported writable geometry")
	}
	if err = diskfs.CreateEmpty(image, s); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.Remove(image)
		}
	}()
	file, err := os.OpenFile(image, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			manifest, err = nil, closeErr
		}
	}()
	v := new(fs.Volume)
	if status := v.MountReadWrite(&disk{file}, uint64(s.Blocks)*8); status != fs.OK {
		return nil, fmt.Errorf("mount writable: status %d", status)
	}
	for _, f := range files {
		if err = parents(v, f.entry.Path); err != nil {
			return nil, err
		}
		id, status := v.Create(f.entry.Path)
		if status != fs.OK {
			return nil, fmt.Errorf("create %s: status %d", f.entry.Path, status)
		}
		for off := 0; off < len(f.data); {
			count := len(f.data) - off
			if count > 4096 {
				count = 4096
			}
			n, status := v.WriteAt(id, uint64(off), f.data[off:off+count])
			if status != fs.OK || n != count {
				return nil, fmt.Errorf("write %s at %d: status %d", f.entry.Path, off, status)
			}
			off += count
		}
	}
	if err = file.Sync(); err != nil {
		return nil, err
	}
	return verify(image, files)
}
func Verify(image string, entries []Entry) ([]ManifestEntry, error) {
	files, e := prepare(entries)
	if e != nil {
		return nil, e
	}
	return verify(image, files)
}
