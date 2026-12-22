// Command checkelf validates real disk program artifacts with the kernel parser.
package main

import (
	"fmt"
	"os"

	"originos/internal/elf"
)

func main() {
	if len(os.Args) < 2 {
		panic("usage: go run ./programs/checkelf path.elf ...")
	}
	for _, path := range os.Args[1:] {
		data, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		image, status := elf.Parse(data, elf.Policy{MinVA: 0x40000000, MaxVA: 0x41000000})
		if status != elf.OK || image.PageCount() > 32 {
			panic(fmt.Sprintf("%s: status=%v pages=%d", path, status, image.PageCount()))
		}
		var page [4096]byte
		for i := 0; i < image.SegmentCount(); i++ {
			segment, status := image.Segment(i)
			if status != elf.OK {
				panic(status)
			}
			for address := segment.PageStart(); address < segment.PageEnd(); address += 4096 {
				if _, status = image.Page(i, address, page[:]); status != elf.OK {
					panic(status)
				}
			}
		}
		fmt.Printf("PASS %s: bytes=%d pages=%d entry=%#x\n", path, len(data), image.PageCount(), image.Entry())
	}
}
