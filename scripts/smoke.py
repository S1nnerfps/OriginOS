#!/usr/bin/env python3
"""Exercise the real OriginOS serial shell under QEMU (Linux/WSL)."""

import json
import math
import os
from pathlib import Path
import selectors
import subprocess
import sys
import time


def main():
    root = Path(__file__).resolve().parents[1]
    build = root / "build"
    build.mkdir(exist_ok=True)
    command = [
        os.environ.get("QEMU", "qemu-system-riscv64"),
        "-machine", "virt", "-bios", "none", "-m", "128M", "-smp", "1",
        "-display", "none", "-audiodev", "none,id=noaudio", "-serial", "stdio",
        "-monitor", "none", "-kernel", "build/kernel.elf",
    ]
    started = time.monotonic()
    serial = bytearray()
    checks = []
    proc = None
    selector = selectors.DefaultSelector()
    report = {"passed": False, "command": command, "checks": checks}

    def pump(timeout):
        if not selector.get_map():
            time.sleep(min(timeout, 0.01))
            return
        for key, _ in selector.select(timeout):
            chunk = os.read(key.fd, 65536)
            if chunk:
                serial.extend(chunk)
            else:
                selector.unregister(key.fileobj)

    def wait_for(marker, offset, timeout):
        deadline = time.monotonic() + timeout
        expected = marker.encode("ascii")
        while True:
            if expected in serial[offset:]:
                return
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout after {timeout:g}s waiting for {marker!r}")
            pump(min(remaining, 0.2))
            if proc.poll() is not None:
                # Collect output already in the pipe before reporting an early exit.
                while selector.get_map():
                    pump(0)
                if expected in serial[offset:]:
                    return
                raise RuntimeError(
                    f"QEMU exited ({proc.returncode}) before {marker!r}"
                )

    def check(name, action):
        entry = {"name": name, "passed": False}
        checks.append(entry)
        t0 = time.monotonic()
        try:
            action()
            entry["passed"] = True
        except Exception as exc:
            entry["error"] = str(exc)
            raise
        finally:
            entry["elapsed_seconds"] = round(time.monotonic() - t0, 3)

    def exchange(text, marker, timeout):
        offset = len(serial)
        proc.stdin.write((text + "\n").encode("ascii"))
        proc.stdin.flush()
        wait_for(marker, offset, timeout)

    try:
        timeout = float(os.environ.get("BOOT_TIMEOUT", "20"))
        if not math.isfinite(timeout) or timeout <= 0:
            raise ValueError("BOOT_TIMEOUT must be a finite positive number")
        if not (build / "kernel.elf").is_file():
            raise FileNotFoundError("build/kernel.elf is missing; build the kernel first")
        proc = subprocess.Popen(
            command, cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT, bufsize=0,
        )
        selector.register(proc.stdout, selectors.EVENT_READ)
        check("boot", lambda: wait_for("OriginOS ready", 0, timeout))
        check("dtb_memory", lambda: wait_for("DTB memory:", 0, timeout))
        check("kernel_permissions", lambda: wait_for("PASS kernel permissions: text RX, rodata R, data RW/NX", 0, timeout))
        timer_pass = "PASS timer: repeated S/U delivery, mask/unmask, register and SIE restore"
        check("timer_interrupts", lambda: wait_for(timer_pass, 0, timeout))
        process_pass = "PASS processes: independent roots/stacks, 2 tasks x 3 yields, cross-page copies, fault isolation, no leaks"

        def process_order(offset):
            lines = bytes(serial[offset:]).splitlines()
            messages = [line for line in lines if line in (b"pA", b"pB")]
            if len(messages) != 12 or any(
                messages[start:start+6] not in ([b"pA", b"pB"] * 3, [b"pB", b"pA"] * 3)
                for start in (0, 6)
            ):
                raise RuntimeError(f"incorrect real user-process output order: {messages!r}")

        def process_boot():
            wait_for(process_pass, 0, timeout)
            process_order(0)

        check("cooperative_processes", process_boot)
        preempt_pass = "PASS preemption: two CPU-bound U tasks, no yield, repeated timer switches, registers/data and no leaks"
        check("preemptive_processes", lambda: wait_for(preempt_pass, 0, timeout))
        sleep_pass = "PASS sleep/wakeup: two timed U tasks, zero/invalid duration, WFI idle, registers/data and no leaks"
        check("sleep_wakeup", lambda: wait_for(sleep_pass, 0, timeout))
        elf_pass = "PASS ELF exec: real ET_EXEC/argv/BSS, same PID replacement, invalid/allocation rollback, no leaks"

        def elf_output(offset):
            end = serial.index(elf_pass.encode("ascii"), offset)
            messages = [line for line in bytes(serial[offset:end]).splitlines()
                        if line in (b"ELF first", b"ELF exec second")]
            if messages != [b"ELF first", b"ELF exec second"]:
                raise RuntimeError(f"incorrect real ELF output order: {messages!r}")

        def elf_boot():
            wait_for(elf_pass, 0, timeout)
            elf_output(0)

        check("elf_exec", elf_boot)
        family_pass = "PASS fork/wait: shared read-only pages, private writes, wait retry, child exec, orphan reap, allocation rollback"

        def family_output(offset):
            start = serial.index(elf_pass.encode("ascii"), offset)
            end = serial.index(family_pass.encode("ascii"), start)
            messages = [line for line in bytes(serial[start:end]).splitlines()
                        if line in (b"ELF exec second", b"FORK parent")]
            if messages != [b"ELF exec second", b"FORK parent"]:
                raise RuntimeError(f"incorrect fork/exec/wait output order: {messages!r}")

        def family_boot():
            wait_for(family_pass, 0, timeout)
            family_output(0)

        check("fork_wait", family_boot)
        pipe_pass = "PASS pipes: 640 bytes, blocked read/write, fork/exec FDs, EOF/broken, dup/close and no leaks"

        def pipe_output(offset):
            start = serial.index(family_pass.encode("ascii"), offset)
            end = serial.index(pipe_pass.encode("ascii"), start)
            messages = [line for line in bytes(serial[start:end]).splitlines()
                        if line in (b"PIPE reader", b"PIPE parent")]
            if messages != [b"PIPE reader", b"PIPE parent"]:
                raise RuntimeError(f"incorrect real pipeline output order: {messages!r}")

        def pipe_boot():
            wait_for(pipe_pass, 0, timeout)
            pipe_output(0)

        check("pipes", pipe_boot)
        check("uart_interrupts", lambda: wait_for("PASS UART IRQ: hardware loopback, ring ordering/overflow/wrap, PLIC claim/complete", 0, timeout))
        check("help", lambda: exchange("help", "help mem test shutdown", timeout))

        def serial_burst():
            offset = len(serial)
            proc.stdin.write(b"help\n" * 16)
            proc.stdin.flush()
            marker = b"help mem test shutdown"
            for _ in range(16):
                wait_for(marker.decode("ascii"), offset, timeout)
                offset = serial.index(marker, offset) + len(marker)

        check("uart_serial_burst", serial_burst)
        check("uart_long_line", lambda: exchange("x" * 96, "command too long", timeout))
        check("uart_after_long_line", lambda: exchange("help", "help mem test shutdown", timeout))
        check("uart_irq_stats", lambda: exchange("irq", "PLIC claims=", timeout))

        def selftests():
            # Repeat to detect a return path that leaves SIE masked or corrupts
            # the saved kernel/user stack only after the first invocation.
            for _ in range(3):
                offset = len(serial)
                exchange("test", "ALL TESTS PASSED", timeout)
                if timer_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without timer validation")
                if process_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without real process validation")
                process_order(offset)
                if preempt_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without preemption validation")
                if sleep_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without sleep/wakeup validation")
                if elf_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without ELF exec validation")
                elf_output(offset)
                if family_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without fork/wait validation")
                family_output(offset)
                if pipe_pass.encode("ascii") not in serial[offset:]:
                    raise RuntimeError("selftests returned without pipe validation")
                pipe_output(offset)

        check("kernel_selftests", selftests)
        check("memory_stats", lambda: exchange("mem", "free pages", timeout))

        def shutdown():
            proc.stdin.write(b"shutdown\n")
            proc.stdin.flush()
            deadline = time.monotonic() + timeout
            while proc.poll() is None:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise TimeoutError(f"QEMU did not shut down within {timeout:g}s")
                pump(min(remaining, 0.2))
            while selector.get_map():
                pump(0)
            if proc.returncode != 0:
                raise RuntimeError(f"QEMU shutdown exit code: {proc.returncode}")

        check("shutdown", shutdown)
        report["passed"] = True
    except Exception as exc:
        report["error"] = f"{type(exc).__name__}: {exc}"
    finally:
        if proc is not None:
            if proc.poll() is None:
                proc.kill()
            # communicate drains output even if a timeout occurred mid-line.
            remaining, _ = proc.communicate()
            if remaining:
                serial.extend(remaining)
            report["qemu_exit_code"] = proc.returncode
        selector.close()
        report["elapsed_seconds"] = round(time.monotonic() - started, 3)
        (build / "smoke.log").write_bytes(serial)
        (build / "test-report.json").write_text(
            json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
        )

    if report["passed"]:
        print("OriginOS smoke: PASS (boot, help, selftests, memory, shutdown)")
        return 0
    print(f"OriginOS smoke: FAIL: {report.get('error', 'unknown error')}", file=sys.stderr)
    print("See build/smoke.log and build/test-report.json", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
