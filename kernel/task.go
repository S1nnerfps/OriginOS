//go:build originos

package main

import "originos/internal/proc"

// Only the single-hart scheduler updates these counters. Class numbers
// correspond to TASK_LIST, TASK_SHELL and TASK_DISPLAY in user/abi.h.
type taskAccounting struct {
	started, finished, denied, boosts, execFailed uint64
	peak                                          [4]int
	lastKind                                      uint8
	limit, estimate                               int
}

var taskStats taskAccounting

func (s *taskAccounting) observe(kind uint8, n int) {
	if n > s.peak[kind] {
		s.peak[kind] = n
	}
}

func dispatchTask(parent proc.Handle, f *proc.TrapFrame) proc.Handle {
	kind := uint8(f.X[10])
	limit, estimate, ok := proc.TaskBudget(int(f.X[11]), taskStats.peak[kind], int(pages.Stats().Free), int(processTable.Stats().Free))
	taskStats.lastKind, taskStats.limit, taskStats.estimate = kind, limit, estimate
	if ok {
		if child, created := forkProcess(parent, limit); created {
			r := &processRecords[child.Slot]
			r.taskKind = kind
			taskStats.observe(kind, r.count)
			taskStats.started++
			if kind == 2 || kind == 3 {
				return child
			}
			return proc.Handle{}
		}
	}
	taskStats.denied++
	f.X[10] = ^uint64(0) - 1 // -2: no child published
	return proc.Handle{}
}

func printTaskStats() {
	puts("tasks started=")
	number(taskStats.started)
	puts(" finished=")
	number(taskStats.finished)
	puts(" denied=")
	number(taskStats.denied)
	puts(" boosts=")
	number(taskStats.boosts)
	puts(" exec_failed=")
	number(taskStats.execFailed)
	puts("\nlast class=")
	number(uint64(taskStats.lastKind))
	puts(" limit=")
	number(uint64(taskStats.limit))
	puts(" estimate=")
	number(uint64(taskStats.estimate))
	puts(" peak_pages=")
	number(uint64(taskStats.peak[taskStats.lastKind]))
	puts("\n")
}
