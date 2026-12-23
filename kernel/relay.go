//go:build originos

package main

import (
	"originos/internal/proc"
	"originos/internal/virtio"
	"originos/internal/vm"
	"runtime/volatile"
	"unsafe"
)

var relayDevice virtio.Console
var relayEnabled bool

//go:extern relay_init_start
var relayInitStart [0]byte

//go:extern relay_init_end
var relayInitEnd [0]byte

//go:extern relay_huginn_start
var relayHuginnStart [0]byte

//go:extern relay_huginn_end
var relayHuginnEnd [0]byte

type relayRole uint8

const (
	relayUnprivileged relayRole = iota
	relayInit
	relayInitChild
	relayHuginn
)

func matchesRelayImage(image []byte, start, end *[0]byte) bool {
	size := int(addr(end) - addr(start))
	if len(image) != size {
		return false
	}
	reference := unsafe.Slice((*byte)(unsafe.Pointer(start)), size)
	for i, b := range reference {
		if image[i] != b {
			return false
		}
	}
	return true
}

// Compare the exact disk bytes that will be loaded, and never inherit relay
// access through fork. Only the boot init can delegate one exec to its child.
func diskELFRelayRole(h proc.Handle, image []byte) relayRole {
	// Task authorization also needs the verified image identity offline.
	// relayCall separately checks that a live relay is enabled.
	path := unsafe.String(&execPath[0], execPathLength)
	previous := &processRecords[h.Slot]
	if h.PID == 1 && previous.handle.PID == 0 && path == "/sbin/init" &&
		matchesRelayImage(image, &relayInitStart, &relayInitEnd) {
		return relayInit
	}
	if previous.relayRole == relayInitChild && path == "/bin/huginn" &&
		matchesRelayImage(image, &relayHuginnStart, &relayHuginnEnd) {
		return relayHuginn
	}
	return relayUnprivileged
}

func initRelay() {
	for base := uintptr(0x10001000); base <= 0x10008000; base += 4096 {
		if volatile.LoadUint32((*uint32)(unsafe.Pointer(base))) != 0x74726976 ||
			volatile.LoadUint32((*uint32)(unsafe.Pointer(base+8))) != 3 {
			continue
		}
		workspace := page()
		relayEnabled = relayDevice.Init(base, unsafe.Slice((*byte)(unsafe.Pointer(uintptr(workspace))), 4096), clockCounts) == virtio.OK
		if relayEnabled {
			puts("Huginn relay: dedicated VirtIO console ready\n")
		} else {
			puts("Huginn relay: VirtIO console initialization failed\n")
		}
		return
	}
}

// Relay calls are serialized on the single hart. Reads with no data return 0.
func relayCall(r *processRecord, operation, address, length uint64) uint64 {
	const failure = ^uint64(0)
	// Gate every operation, including availability and abort. A guest tool
	// must not be able to invalidate the session owned by Huginn.
	if r.relayRole != relayHuginn || !relayEnabled || !relayDevice.Ready() {
		return failure
	}
	switch operation {
	case 0:
		return 0
	case 3:
		// A lost frame boundary invalidates this physical stream until reboot.
		relayEnabled = false
		return 0
	}
	if length == 0 || length > uint64(len(processBuffer)) {
		return failure
	}
	data := processBuffer[:int(length)]
	space := processSpace(r)
	switch operation {
	case 1:
		n, err := relayDevice.Peek(data)
		if err != virtio.OK {
			return failure
		}
		if n == 0 {
			return 0
		}
		if _, err := space.CopyOut(address, data[:n]); err != vm.OK {
			return failure
		}

		// Commit only after delivery: dropping a prefix on CopyOut failure
		// would desynchronize every later frame on this stream.
		relayDevice.Consume(n)
		return uint64(n)
	case 2:
		n, err := space.CopyIn(data, address)
		if err == vm.OK && n == len(data) && relayDevice.Write(data, 200000) == virtio.OK {
			return length
		}
	}
	return failure
}
