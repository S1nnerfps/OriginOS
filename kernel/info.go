//go:build originos

package main

import (
	"originos/internal/file"
	"originos/internal/pipe"
	"originos/internal/proc"
)

func systemInfo(kind uint64) uint64 {
	switch kind {
	case 0:
		s := pages.Stats()
		number(uint64(s.Free))
		puts(" free pages / ")
		number(uint64(s.Total))
		puts(" total (4 KiB)\n")
	case 1:
		printIRQStats()
	case 2:
		s := processTable.Stats()
		f := openFiles.Stats()
		p := kernelPipes.Stats()
		puts("processes=")
		number(uint64(proc.MaxProcs - s.Free))
		puts(" file_objects=")
		number(uint64(f.Objects))
		puts(" file_refs=")
		number(uint64(f.References))
		puts(" pipes=")
		number(uint64(p.Pipes))
		puts("\n")
	case 3:
		printTaskStats()
		printDependencies()
	case 4:
		return uint64(proc.PlanWidth(int(pages.Stats().Free), int(processTable.Stats().Free),
			pipe.MaxPipes-int(kernelPipes.Stats().Pipes), file.MaxObjects-int(openFiles.Stats().Objects)))
	default:
		return ^uint64(0)
	}
	return 0
}
