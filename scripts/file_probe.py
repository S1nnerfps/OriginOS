#!/usr/bin/env python3
"""Main S-mode kernel/user FD acceptance; restart the same real VirtIO disk."""
import json
import os
from pathlib import Path
import selectors
import subprocess
import tempfile
import time

ROOT=Path(__file__).resolve().parents[1]
os.chdir(ROOT)
build=ROOT/'build'
image=build/'kernel-files.img'
with tempfile.TemporaryDirectory(prefix='files-fixture-',dir=build) as temporary:
    fresh=Path(temporary)/'empty.img'
    subprocess.run(['go','run','./cmd/mkfs','-image',str(fresh)],check=True,capture_output=True,text=True)
    os.replace(fresh,image)
report={'passed':False,'runs':[]}

def boot(round):
    command=[os.environ.get('QEMU','qemu-system-riscv64'),'-machine','virt','-bios','none',
             '-m','128M','-smp','1','-display','none','-audiodev','none,id=noaudio',
             '-monitor','none','-serial','stdio','-kernel','build/kernel.elf',
             '-global','virtio-mmio.force-legacy=false','-drive',f'file={image},if=none,format=raw,id=root',
             '-device','virtio-blk-device,drive=root']
    record={'command':command,'passed':False};report['runs'].append(record)
    serial=bytearray();p=subprocess.Popen(command,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,bufsize=0)
    selector=selectors.DefaultSelector();selector.register(p.stdout,selectors.EVENT_READ)
    def wait(marker,offset=0,timeout=25):
        deadline=time.monotonic()+timeout;needle=marker.encode()
        while needle not in serial[offset:]:
            if time.monotonic()>deadline:raise TimeoutError(f'timeout waiting for {marker}')
            for key,_ in selector.select(.1):
                chunk=os.read(key.fd,65536)
                if chunk:serial.extend(chunk)
                else:selector.unregister(key.fileobj)
            if b'FAIL' in serial or b'KERNEL TRAP' in serial:raise RuntimeError('kernel/user test failure')
            if p.poll() is not None and needle not in serial[offset:]:raise RuntimeError(f'QEMU exited {p.returncode} before {marker}')
    def send(data):p.stdin.write(data);p.stdin.flush()
    try:
        wait('OriginOS ready')
        wait('Storage: OriginFS mounted read/write in S-mode')
        wait('FILES created' if round==0 else 'FILES persisted')
        wait('PASS files: S-mode disk, user FD/dup/fork offsets, unlink-open, directory, truncate and no leaks')
        offset=len(serial);send(b'ttytest\n');wait('TTY waiting',offset)
        # No input yet: process must remain blocked, not return failure/EOF.
        time.sleep(.1)
        send(b'Z');wait('PASS TTY blocking read and invalid-copyout retry',offset)
        offset=len(serial);send(b'test\n');wait('ALL TESTS PASSED',offset)
        if b'FILES persisted' not in serial[offset:]:raise RuntimeError('same-boot persisted read missing')
        send(b'shutdown\n');wait('OriginOS shutdown');p.wait(timeout=10)
        if p.returncode!=0:raise RuntimeError(f'QEMU exit {p.returncode}')
        record['passed']=True;record['exit_code']=p.returncode
    finally:
        if p.poll() is None:p.kill();p.wait()
        selector.close();(build/f'kernel-files-{round}.log').write_bytes(serial)

try:
    boot(0);boot(1);report['passed']=True
    print('PASS main kernel disk/FD, fork shared offsets, unlink-open, TTY and reboot persistence (2 boots)')
finally:
    (build/'kernel-files-report.json').write_text(json.dumps(report,indent=2)+'\n')
