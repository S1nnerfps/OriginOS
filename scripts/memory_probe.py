#!/usr/bin/env python3
"""Boot QEMU with an extra DTB reservation and check the chosen page arena."""
import json
import os
from pathlib import Path
import re
import selectors
import struct
import subprocess
import time

ROOT=Path(__file__).resolve().parents[1]
os.chdir(ROOT)
build=ROOT/'build'
qemu=os.environ.get('QEMU','qemu-system-riscv64')
base=[qemu,'-bios','none','-m','128M','-smp','1','-display','none','-audiodev','none,id=noaudio','-monitor','none']
reservation_start,reservation_size=0x80200000,0x100000
report={'passed':False,'reserved_start':reservation_start,'reserved_size':reservation_size}
serial=bytearray()
proc=None
try:
    source=build/'memory-original.dtb'
    subprocess.run(base+['-machine',f'virt,dumpdtb={source}','-serial','none'],check=True,capture_output=True,timeout=15)
    blob=source.read_bytes()
    header=list(struct.unpack('>10I',blob[:40]))
    assert header[0]==0xd00dfeed
    total,offset=header[1],header[4]
    modified=bytearray(blob[:offset]+struct.pack('>QQ',reservation_start,reservation_size)+blob[offset:total])
    header[1]+=16
    for field in (2,3):
        if header[field]>=offset:header[field]+=16
    modified[:40]=struct.pack('>10I',*header)
    target=build/'memory-reserved.dtb'
    target.write_bytes(modified)
    command=base+['-machine','virt','-serial','stdio','-dtb',str(target),'-kernel','build/kernel.elf']
    report['command']=command
    proc=subprocess.Popen(command,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,bufsize=0)
    with selectors.DefaultSelector() as selector:
        selector.register(proc.stdout,selectors.EVENT_READ)
        deadline=time.monotonic()+20
        while b'OriginOS ready' not in serial:
            if time.monotonic()>deadline:raise TimeoutError('reserved DTB boot timeout')
            for key,_ in selector.select(0.2):
                chunk=os.read(key.fd,65536)
                if not chunk:raise RuntimeError('QEMU exited before ready')
                serial.extend(chunk)
    match=re.search(rb'arena (0x[0-9a-f]+)\.\.(0x[0-9a-f]+)',serial)
    if not match:raise RuntimeError('missing actual allocator arena')
    start,end=(int(v,16) for v in match.groups())
    report.update(arena_start=start,arena_end=end)
    if not (end<=reservation_start or start>=reservation_start+reservation_size):
        raise RuntimeError('allocator includes reserved memory')
    if start<reservation_start+reservation_size:
        raise RuntimeError('largest free range was not selected after the reservation')
    output,_=proc.communicate(b'shutdown\n',timeout=10)
    serial.extend(output)
    if proc.returncode!=0:raise RuntimeError(f'QEMU exit {proc.returncode}')
    report.update(passed=True,qemu_exit_code=proc.returncode)
except Exception as error:
    report['error']=str(error)
finally:
    if proc is not None and proc.poll() is None:
        proc.kill()
        output,_=proc.communicate()
        serial.extend(output)
    (build/'memory-probe.log').write_bytes(serial)
    (build/'memory-probe.json').write_text(json.dumps(report,indent=2)+'\n')
if not report['passed']:raise SystemExit('Memory reservation probe FAIL: '+report.get('error','unknown'))
print('Memory reservation probe PASS: real QEMU DTB reservation excluded from arena')
