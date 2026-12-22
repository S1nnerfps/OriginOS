//go:build !originos

package fsimage

import (
	"fmt"
	"os"

	"originos/internal/diskfs"
	"originos/internal/fs"
)

// recoveryDisk applies committed journal records in memory. Even a damaged
// image is always opened read-only on the host.
type recoveryDisk struct {
	source  disk
	sectors map[uint64][512]byte
}

func (d *recoveryDisk) ReadSector(sector uint64, b []byte) bool {
	if data, ok := d.sectors[sector]; ok {
		return copy(b, data[:]) == 512
	}
	return d.source.ReadSector(sector, b)
}

func (d *recoveryDisk) WriteSector(sector uint64, b []byte) bool {
	if len(b) != 512 {
		return false
	}
	d.sectors[sector] = [512]byte(b)
	return true
}

func (*recoveryDisk) Flush() bool { return true }

// RecoverFile checks the mount and reads the requested regular file after
// journal replay. An empty guest path requests the mount check only.
func RecoverFile(image, guestPath string) ([]byte, error) {
	f, err := os.Open(image)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < diskfs.BlockSize || info.Size()%diskfs.BlockSize != 0 {
		return nil, fmt.Errorf("invalid OriginFS image size")
	}
	device := recoveryDisk{source: disk{file: f}, sectors: make(map[uint64][512]byte)}
	var volume fs.Volume
	if status := volume.Mount(&device, uint64(info.Size()/512)); status != fs.OK {
		return nil, fmt.Errorf("OriginFS mount check failed: %v", status)
	}
	if guestPath == "" {
		return nil, nil
	}
	id, status := volume.Lookup(guestPath)
	if status != fs.OK {
		return nil, fmt.Errorf("lookup %q: %v", guestPath, status)
	}
	node, status := volume.Stat(id)
	if status != fs.OK || node.Type != diskfs.TypeFile {
		return nil, fmt.Errorf("not a readable regular file: %q (status %v)", guestPath, status)
	}
	data := make([]byte, int(node.Size))
	if n, status := volume.ReadAt(id, 0, data); status != fs.OK || n != len(data) {
		return nil, fmt.Errorf("incomplete read of %q: %v", guestPath, status)
	}
	return data, nil
}
