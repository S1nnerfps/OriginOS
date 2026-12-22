#!/usr/bin/env python3
"""Build an isolated bare-metal disk probe and verify its private disk image."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import struct
import zlib

ROOT=Path(__file__).resolve().parents[1]
os.chdir(ROOT)
tools=Path.home()/'originos-tools'
os.environ['PATH']=f'{tools}/go/bin:{tools}/tinygo/bin:'+os.environ['PATH']
os.environ['GOFLAGS']='-buildvcs=false'
os.environ['GOTOOLCHAIN']='local'
os.environ['GOPROXY']='off'
build=ROOT/'build'
build.mkdir(exist_ok=True)
report={'passed':False,'checks':[]}

def populated_fixture(original):
    image=bytearray(original)
    data_start=int.from_bytes(image[4096+48:4096+52],'little')
    bitmap=int.from_bytes(image[4096+32:4096+36],'little')
    inode_start=int.from_bytes(image[4096+40:4096+44],'little')
    def mark(block):image[bitmap*4096+block//8]|=1<<(block%8)
    def inode(number,kind,links,size,addresses):
        raw=bytearray(128)
        struct.pack_into('<HHHHQ',raw,0,kind,links,0,0,size)
        struct.pack_into('<13I',raw,16,*(addresses+[0]*(13-len(addresses))))
        struct.pack_into('<I',raw,68,1)
        struct.pack_into('<I',raw,124,zlib.crc32(raw[:124]))
        image[inode_start*4096+number*128:inode_start*4096+(number+1)*128]=raw
    def entry(block,index,number,name):
        raw=struct.pack('<I',number)+name.encode('ascii')+bytes(28-len(name))
        image[block*4096+index*32:block*4096+(index+1)*32]=raw
    inode(1,2,3,128,[data_start])
    for index,(number,name) in enumerate(((1,'.'),(1,'..'),(2,'large'),(3,'sub'))):entry(data_start,index,number,name)
    direct=[data_start+1+i*2 for i in range(12)]
    indirect,last=data_start+30,data_start+32
    inode(2,1,1,13*4096-37,direct+[indirect])
    for logical,block in enumerate(direct+[last]):
        mark(block)
        length=4096 if logical<12 else 4096-37
        image[block*4096:block*4096+length]=bytes(((logical*4096+i)*7+19)%251 for i in range(length))
    mark(indirect);struct.pack_into('<I',image,indirect*4096,last)
    sub,tiny=data_start+40,data_start+42
    mark(sub);mark(tiny);inode(3,2,2,96,[sub]);inode(4,1,1,5,[tiny])
    for index,(number,name) in enumerate(((3,'.'),(1,'..'),(4,'tiny'))):entry(sub,index,number,name)
    image[tiny*4096:tiny*4096+5]=b'hello'
    image[-512]=3
    return image

def check(name,ok,**details):
    report['checks'].append({'name':name,'passed':bool(ok),**details})
    if not ok:raise RuntimeError(name)

try:
    tinygo=shutil.which('tinygo')
    if not tinygo:raise RuntimeError('TinyGo missing')
    tgroot=Path(subprocess.check_output([tinygo,'env','TINYGOROOT'],text=True).strip())
    shutil.copyfile(ROOT/'runtime/runtime_originos.go',tgroot/'src/runtime/runtime_originos.go')
    target=json.loads((ROOT/'targets/origin-riscv64.json').read_text())
    target['linkerscript']=os.path.relpath(ROOT/'probes/virtio/kernel.ld',tgroot)
    target['extra-files'] += [os.path.relpath(ROOT/'probes/virtio/boot.S',tgroot)]
    config=build/'virtio-probe-target.json'
    config.write_text(json.dumps(target,indent=2)+'\n')
    subprocess.run([tinygo,'build','-target',str(config),'-o','build/virtio-probe.elf','./probes/virtio'],check=True)
    report['compiler']=subprocess.check_output([tinygo,'version'],text=True).strip()
    report['elf_sha256']=hashlib.sha256((build/'virtio-probe.elf').read_bytes()).hexdigest()
    qemu=os.environ.get('QEMU') or str(tools/'qemu/usr/bin/qemu-system-riscv64')
    common=[qemu,'-machine','virt','-bios','none','-m','128M','-smp','1','-display','none','-audiodev','none,id=noaudio','-serial','stdio','-monitor','none','-kernel','build/virtio-probe.elf']
    initial=bytearray(1024*1024)
    initial[:512]=bytes((i*17+3)%256 for i in range(512))
    disk=build/'virtio-probe.img'
    disk.write_bytes(initial)
    for mode,readonly,legacy in (('writable',False,False),('readonly',True,False),('legacy',True,True)):
        before=disk.read_bytes()
        command=common+['-global',f'virtio-mmio.force-legacy={"true" if legacy else "false"}','-drive',f'file={disk},format=raw,if=none,id=probe_disk,readonly={"on" if readonly else "off"}','-device','virtio-blk-device,drive=probe_disk']
        result=subprocess.run(command,capture_output=True,timeout=30)
        log=result.stdout+result.stderr
        (build/f'virtio-{mode}.log').write_bytes(log)
        marker=b'PASS legacy transport rejected without DMA' if legacy else b'ALL VIRTIO TESTS PASSED'
        check(mode+'_guest',result.returncode==0 and marker in log,exit_code=result.returncode,command=command)
        after=disk.read_bytes()
        if readonly:
            check(mode+'_host_unchanged',after==before)
        else:
            expected=bytearray(initial)
            for n in range(40):expected[(n+1)*512:(n+2)*512]=bytes((n*7+i*11+9)%256 for i in range(512))
            check('writable_host_contents',after==expected)
    report['disk_sha256']=hashlib.sha256(disk.read_bytes()).hexdigest()
    # Create a separate empty filesystem and read its metadata through actual
    # VirtIO DMA in the same allocation-free guest, without mounting it.
    import tempfile
    with tempfile.TemporaryDirectory(prefix='originfs-probe-',dir=build) as temporary:
        filesystem=Path(temporary)/'originfs.img'
        subprocess.run(['go','run','./cmd/mkfs','-image',str(filesystem)],check=True)
        before=hashlib.sha256(filesystem.read_bytes()).hexdigest()
        command=common+['-global','virtio-mmio.force-legacy=false','-drive',f'file={filesystem},format=raw,if=none,id=probe_disk,readonly=on','-device','virtio-blk-device,drive=probe_disk']
        result=subprocess.run(command,capture_output=True,timeout=30)
        log=result.stdout+result.stderr
        (build/'virtio-originfs.log').write_bytes(log)
        check('originfs_guest_metadata',result.returncode==0 and b'PASS OriginFS superblock/inode/root directory via VirtIO DMA' in log,exit_code=result.returncode,command=command)
        check('originfs_host_unchanged',hashlib.sha256(filesystem.read_bytes()).hexdigest()==before)
        original=filesystem.read_bytes()
        data_start=int.from_bytes(original[4096+48:4096+52],'little')
        for phase,marker in ((1,b'PASS journal durable commit stop before home installation'),(2,b'PASS journal recovered two home blocks after guest restart')):
            # Only the private test image's last free sector carries harness
            # control. It is not a journal or public filesystem format field.
            with filesystem.open('r+b') as control:
                control.seek(-512,os.SEEK_END)
                control.write(bytes([phase])+bytes(511));control.flush();os.fsync(control.fileno())
            command=common+['-global','virtio-mmio.force-legacy=false','-drive',f'file={filesystem},format=raw,if=none,id=probe_disk,readonly=off','-device','virtio-blk-device,drive=probe_disk']
            result=subprocess.run(command,capture_output=True,timeout=30)
            log=result.stdout+result.stderr
            (build/f'virtio-journal-{phase}.log').write_bytes(log)
            check(f'journal_phase_{phase}',result.returncode==0 and marker in log,exit_code=result.returncode,command=command)
            if phase==2:
                check('block_cache_transaction_guest',b'PASS block cache: shared hits, unique leases, abort rollback, journal commit, eviction reload' in log)
            if phase==1:
                committed=filesystem.read_bytes()
                check('journal_commit_marker_durable',committed[8192:8200]==b'ORIGLOG1')
                check('journal_homes_unchanged_before_recovery',committed[(data_start+1)*4096:(data_start+3)*4096]==bytes(8192))
        after=filesystem.read_bytes()
        expected=bytearray(original)
        for block,value in ((3,0x6a),(4,0xb5),(data_start+1,0x6a),(data_start+2,0xb5)):
            expected[block*4096:(block+1)*4096]=bytes([value])*4096
        for block in (3,data_start+1):
            expected[block*4096+17:block*4096+20]=b'123'
        expected[-512:]=bytes([2])+bytes(511)
        check('journal_recovery_exact_host_image',after==expected)
        populated=Path(temporary)/'populated.img'
        populated.write_bytes(populated_fixture(original))
        before=hashlib.sha256(populated.read_bytes()).hexdigest()
        command=common+['-global','virtio-mmio.force-legacy=false','-drive',f'file={populated},format=raw,if=none,id=probe_disk,readonly=on','-device','virtio-blk-device,drive=probe_disk']
        result=subprocess.run(command,capture_output=True,timeout=30)
        log=result.stdout+result.stderr
        (build/'virtio-filesystem.log').write_bytes(log)
        check('originfs_read_path_guest',result.returncode==0 and b'PASS OriginFS mount/path/direct-indirect/EOF via VirtIO' in log,exit_code=result.returncode,command=command)
        check('originfs_read_path_image_unchanged',hashlib.sha256(populated.read_bytes()).hexdigest()==before)
        writable=Path(temporary)/'writable.img'
        writable.write_bytes(original)
        inode_start=int.from_bytes(original[4096+40:4096+44],'little')
        bitmap_start=int.from_bytes(original[4096+32:4096+36],'little')
        bitmap_blocks=int.from_bytes(original[4096+36:4096+40],'little')
        def read_inode(image,number):
            raw=image[inode_start*4096+number*128:inode_start*4096+(number+1)*128]
            if not any(raw):return None
            check(f'inode_{number}_crc',int.from_bytes(raw[124:],'little')==zlib.crc32(raw[:124]))
            return struct.unpack_from('<HHHHQ13I',raw)
        for phase,marker in ((4,b'PASS writable OriginFS create/mkdir/write/indirect durable'),(5,b'PASS writable OriginFS reboot/read/unlink/reclaim/zero-reuse')):
            with writable.open('r+b') as control:
                control.seek(-512,os.SEEK_END);control.write(bytes([phase])+bytes(511));control.flush();os.fsync(control.fileno())
            command=common+['-global','virtio-mmio.force-legacy=false','-drive',f'file={writable},format=raw,if=none,id=probe_disk,readonly=off','-device','virtio-blk-device,drive=probe_disk']
            result=subprocess.run(command,capture_output=True,timeout=30)
            log=result.stdout+result.stderr;(build/f'virtio-fs-write-{phase}.log').write_bytes(log)
            check(f'originfs_write_phase_{phase}',result.returncode==0 and marker in log,exit_code=result.returncode,command=command)
            image=writable.read_bytes()
            if phase==4:
                node=read_inode(image,3)
                check('created_file_inode',node is not None and node[0]==1 and node[4]==12*4096+37)
                addresses=list(node[5:17])
                indirect=node[17]
                addresses.append(int.from_bytes(image[indirect*4096:indirect*4096+4],'little'))
                content=b''.join(image[b*4096:(b+1)*4096] for b in addresses)[:node[4]]
                expected=bytearray((i*5+23)%256 for i in range(node[4]));expected[4093:4101]=b'change!!'
                check('created_file_exact_host_contents',content==expected)
            else:
                check('freed_bitmap_matches_initial',image[bitmap_start*4096:(bitmap_start+bitmap_blocks)*4096]==original[bitmap_start*4096:(bitmap_start+bitmap_blocks)*4096])
                check('freed_inodes_zero',read_inode(image,2) is None and read_inode(image,3) is None)
                root=read_inode(image,1);check('root_links_reclaimed',root[1]==2)
                check('filesystem_commit_sector_empty',image[8192:8704]==bytes(512))
    report['passed']=True
except Exception as error:
    report['error']=f'{type(error).__name__}: {error}'
finally:
    (build/'virtio-probe.json').write_text(json.dumps(report,indent=2)+'\n')
if not report['passed']:
    print('VirtIO probe FAIL: '+report.get('error','unknown'),file=sys.stderr)
    raise SystemExit(1)
print('VirtIO probe PASS: DMA disk read/write/flush, ring wrap, RO rejection, reset, host image verified')
