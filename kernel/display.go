//go:build originos

package main

import (
	"device/riscv"
	"math/bits"
	"originos/internal/proc"
	"runtime/volatile"
	"unsafe"
)

const (
	fwConfigBase     = uintptr(0x10100000)
	displayWidth     = 480
	displayHeight    = 320
	displayMaxPixels = 16384
	displayIdle      = 0x0c1118
)

// RAMFB scans out this supervisor-only physical buffer.
var displayPixels [displayWidth * displayHeight]uint32
var displayReady bool
var displayOwner proc.Handle
var displayConfig struct {
	address                              uint64
	format, flags, width, height, stride uint32
}
var displayDMA struct {
	control, length uint32
	address         uint64
}

func fwSelect(selector uint16) {
	volatile.StoreUint16((*uint16)(unsafe.Pointer(fwConfigBase+8)), bits.ReverseBytes16(selector))
}

func fwByte() byte {
	return volatile.LoadUint8((*uint8)(unsafe.Pointer(fwConfigBase)))
}

func fwReadBE(count int) uint32 {
	var value uint32
	for i := 0; i < count; i++ {
		value = value<<8 | uint32(fwByte())
	}
	return value
}

func ramfbSelector() uint16 {
	fwSelect(0)
	if fwReadBE(4) != 0x51454d55 { // QEMU
		return 0
	}
	fwSelect(1)
	if fwByte()&2 == 0 {
		return 0
	}
	fwSelect(0x19)
	count := fwReadBE(4)
	if count > 256 {
		return 0
	}
	const file = "etc/ramfb"
	for i := uint32(0); i < count; i++ {
		size := fwReadBE(4)
		selector := fwReadBE(2)
		fwReadBE(2)
		matches := size == 28 && selector >= 0x20
		for j := 0; j < 56; j++ {
			var want byte
			if j < len(file) {
				want = file[j]
			}
			if fwByte() != want {
				matches = false
			}
		}
		if matches {
			return uint16(selector)
		}
	}
	return 0
}

func initDisplay() {
	selector := ramfbSelector()
	if selector == 0 {
		return
	}
	displayConfig.address = bits.ReverseBytes64(uint64(uintptr(unsafe.Pointer(&displayPixels[0]))))
	displayConfig.format = bits.ReverseBytes32(0x34325258) // DRM_FORMAT_XRGB8888, XR24
	displayConfig.width = bits.ReverseBytes32(displayWidth)
	displayConfig.height = bits.ReverseBytes32(displayHeight)
	displayConfig.stride = bits.ReverseBytes32(displayWidth * 4)
	displayDMA.control = bits.ReverseBytes32(uint32(selector)<<16 | 8 | 16) // select and write
	displayDMA.length = bits.ReverseBytes32(28)
	displayDMA.address = bits.ReverseBytes64(uint64(uintptr(unsafe.Pointer(&displayConfig))))
	riscv.Asm("fence iorw, iorw")
	address := uint64(uintptr(unsafe.Pointer(&displayDMA)))
	volatile.StoreUint64((*uint64)(unsafe.Pointer(fwConfigBase+16)), bits.ReverseBytes64(address))
	start := clockCounts()
	for clockCounts()-start < 1000000 {
		control := bits.ReverseBytes32(volatile.LoadUint32(&displayDMA.control))
		if control == 0 {
			displayReady = true
			fillDisplay(0, 0, displayWidth, displayHeight, displayIdle)
			puts("Huginn display: RAMFB 480x320 ready\n")
			return
		}
		if control&1 != 0 {
			break
		}
	}
	puts("Huginn display: RAMFB setup failed\n")
}

func fillDisplay(x, y, width, height int, color uint32) {
	for row := y; row < y+height; row++ {
		start := row*displayWidth + x
		for i := start; i < start+width; i++ {
			displayPixels[i] = color
		}
	}
	riscv.Asm("fence rw, rw")
}

func releaseDisplay(owner proc.Handle) {
	if displayOwner == owner && owner.PID != 0 {
		displayOwner = proc.Handle{}
		fillDisplay(0, 0, displayWidth, displayHeight, displayIdle)
	}
}

// The caller owns a RAMFB session, never a writable framebuffer mapping.
// Check dimensions before subtracting them from the bounds: x + width
// could wrap for a user-supplied uint64. Browser windows bypass RAMFB.
func displayCall(owner proc.Handle, op, x, y, width, height, color uint64) uint64 {
	const failure = ^uint64(0)
	if !displayReady {
		return failure
	}
	switch op {
	case 0:
		return displayWidth<<16 | displayHeight
	case 1:
		if displayOwner.PID != 0 && displayOwner != owner {
			return failure
		}
		displayOwner = owner
		return 0
	case 2:
		if displayOwner != owner {
			return failure
		}
		releaseDisplay(owner)
		return 0
	case 3:
		if displayOwner != owner || width == 0 || height == 0 ||
			width > displayWidth || height > displayHeight || x > displayWidth-width || y > displayHeight-height ||
			width*height > displayMaxPixels || color > 0xffffff {
			return failure
		}
		fillDisplay(int(x), int(y), int(width), int(height), uint32(color))
		return 0
	default:
		return failure
	}
}
