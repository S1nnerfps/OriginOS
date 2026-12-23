//go:build originos

package main

import (
	"originos/internal/pipe"
	"originos/internal/proc"
)

// Rebuild the graph immediately before sleeping, on the scheduler stack
// with interrupts masked. Do not keep slot references across a context switch.
var dependencyStats struct {
	checks, read, write, wait uint64
	lastPID                   uint64
	lastPeers                 uint16
}

func pipePeers(token pipe.Token, write bool) uint16 {
	kind := fdPipeWrite
	if write {
		kind = fdPipeRead
	}
	var peers uint16
	for i := range processFDs {
		for j := range processFDs[i] {
			d := &processFDs[i][j]
			if d.kind != kind {
				continue
			}
			info, err := kernelPipes.Inspect(d.end)
			check(err == pipe.OK, "dependency pipe lease")
			if info.Token == token {
				peers |= 1 << i
				break
			}
		}
	}
	return peers
}

func childPeers(parent proc.Handle) uint16 {
	var peers uint16
	for i := range processRecords {
		h := processRecords[i].handle
		if h.PID == 0 {
			continue
		}
		s, err := processTable.Get(h)
		if err == proc.OK && s.Parent == parent {
			peers |= 1 << i
		}
	}
	return peers
}

func wouldDeadlock(h proc.Handle) bool {
	var d proc.Dependencies
	for i := range processRecords {
		r := &processRecords[i]
		// Woken tasks can make progress even when the syscall is still pending.
		if r.waiting {
			d[i] = childPeers(r.handle)
		} else if r.io.waiting && r.io.token.ID != 0 {
			d[i] = pipePeers(r.io.token, r.io.write)
		}
	}
	dependencyStats.checks++
	if d.Closed()&(1<<h.Slot) == 0 {
		return false
	}
	dependencyStats.lastPID = h.PID
	dependencyStats.lastPeers = d[h.Slot]
	r := &processRecords[h.Slot]
	if r.waiting {
		dependencyStats.wait++
	} else if r.io.write {
		dependencyStats.write++
	} else {
		dependencyStats.read++
	}
	return true
}

func printDependencies() {
	puts("dependency checks=")
	number(dependencyStats.checks)
	puts(" rejected_read=")
	number(dependencyStats.read)
	puts(" rejected_write=")
	number(dependencyStats.write)
	puts(" rejected_wait=")
	number(dependencyStats.wait)
	puts(" last_pid=")
	number(dependencyStats.lastPID)
	puts(" peer_slots=")
	hex(uint64(dependencyStats.lastPeers))
	puts("\n")
}
