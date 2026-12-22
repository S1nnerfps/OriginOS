#!/usr/bin/env python3
"""Accept disk Huginn across a power cut, or sample the QEMU performance baseline."""
import argparse
import json
import hashlib
import math
import os
from pathlib import Path
import re
import selectors
import shutil
import subprocess
import tempfile
import time

ROOT=Path(__file__).resolve().parents[1]
build=ROOT/'build'
HUGINN = '\nhuginn> '
SHELL = '\norigin$ '
RESOURCES = r'processes=(\d+) file_objects=(\d+) file_refs=(\d+) pipes=(\d+)'
PAGES = r'(\d+) free pages / (\d+) total'
RELEASE_NOTE = '$h show the release note'
BASELINE_BOOTS = 5
BASELINE_REPEATS = 8
READ_LINES = 128
READ_WORDS = 'a' * 63 + ' ' + 'b' * 63
READ_DATA = (READ_WORDS + '\n') * READ_LINES


def resources(result, processes):
    free, total = map(int, re.search(PAGES, result).groups())
    counts = tuple(map(int, re.search(RESOURCES, result).groups()))
    if counts != (processes, 0, 0, 0):
        raise RuntimeError(f'unexpected resources for {processes} processes: {counts}')
    return dict(free_pages=free, total_pages=total, processes=counts[0],
                file_objects=counts[1], file_refs=counts[2], pipes=counts[3])


def boot(round, disk, report, baseline=False):
    command=['bash','scripts/run.sh']
    record={'command':command,'disk':str(disk),'passed':False,'checks':[],
            'host_load_at_boot':os.getloadavg(),'latency_samples':[]};report['runs'].append(record)
    environment=dict(os.environ,ORIGIN_DISK=str(disk))
    if baseline:
        environment.update(ORIGIN_DISPLAY='0', ORIGIN_DISPLAY_BACKEND='none',
                           ORIGIN_RELAY_SOCKET='', ORIGIN_QMP_SOCKET='')
    boot_started = time.monotonic()
    serial=bytearray();p=subprocess.Popen(command,env=environment,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,bufsize=0)
    selector=selectors.DefaultSelector();selector.register(p.stdout,selectors.EVENT_READ)
    def wait(marker,offset=0,timeout=25):
        deadline=time.monotonic()+timeout;needle=marker.encode()
        while needle not in serial[offset:]:
            if time.monotonic()>deadline:raise TimeoutError(f'timeout waiting for {marker}')
            for key,_ in selector.select(.1):
                chunk=os.read(key.fd,65536)
                if chunk:serial.extend(chunk)
                else:selector.unregister(key.fileobj)
            if b'FAIL:' in serial or b'KERNEL TRAP' in serial:raise RuntimeError('kernel test failure')
            if p.poll() is not None and needle not in serial[offset:]:raise RuntimeError(f'QEMU exit {p.returncode} before {marker}')
    def send(data):p.stdin.write(data);p.stdin.flush()
    def exchange(command,expected=None,allow_error=False,raw=None,prompt=SHELL,latency=None):
        offset=len(serial)
        payload=raw if raw is not None else command.encode()+b'\n'
        started=time.monotonic()
        for start in range(0,len(payload),64):
            send(payload[start:start+64])
            if len(payload)>256:time.sleep(.02)
        if not baseline and latency=='hugr.read' and expected:
            wait(expected,offset)
        else:
            wait(prompt,offset)
        elapsed_ms=(time.monotonic()-started)*1000
        wait(prompt,offset)
        result=bytes(serial[offset:]).replace(b'\r',b'').decode('ascii',errors='replace')
        if expected and expected not in result:
            raise RuntimeError(f'{command!r} missing output {expected[:160]!r}: {result[:320]!r}')
        if not allow_error and (any(x in result for x in ('failed', 'cannot ', 'syntax:')) or
                                re.search(r'exited with status (?!0\n)', result)):
            raise RuntimeError(f'{command!r}: {result[:320]!r}')
        if latency:
            record['latency_samples'].append(dict(operation=latency, condition='warm', ms=elapsed_ms))
        record['checks'].append(command);return result
    def huginn(command,expected=None,raw=None,latency=None):
        result=exchange(command,expected,True,raw,HUGINN,latency)
        if 'origin$ ' in result:
            raise RuntimeError(f'{command!r} unexpectedly invoked the shell')
        return result
    def start_debug(command='$s debug shell'):
        exchange(command,'OriginOS user shell',prompt=SHELL)
    def end_debug():
        exchange('exit','\n/bin/sh exited with status 0\n',True,prompt=HUGINN)
    def shutdown_decision(answer):
        offset=len(serial)
        send(b'$s shutdown\n')
        wait('\nconfirm> ',offset)
        if b'Preview: Shut down the current OriginOS instance.' not in serial[offset:]:
            raise RuntimeError('missing shutdown preview')
        send(answer.encode('ascii')+b'\n')
        if answer=='yes':
            wait('OriginOS shutdown',offset)
            p.wait(timeout=10)
            if p.returncode!=0:raise RuntimeError(f'shutdown exit {p.returncode}')
        else:
            wait(HUGINN,offset)
            if b'Operation cancelled.' not in serial[offset:] or b'OriginOS shutdown' in serial[offset:]:
                raise RuntimeError('shutdown cancellation did not return to Huginn')
        record['checks'].append('$s shutdown confirmed' if answer=='yes' else '$s shutdown cancelled')
    def check_huginn_baseline(name, command='$s status', latency=None):
        state=resources(huginn(command,latency=latency),2)
        record[name]=state
        if state!=huginn_baseline:
            raise RuntimeError(f'Huginn resources changed: {huginn_baseline} -> {state}')

    def sample(operation, command, expected, prompt):
        exchange(command, expected, prompt=prompt)
        for _ in range(BASELINE_REPEATS):
            exchange(command, expected, prompt=prompt, latency=operation)

    def compare_tools(huginn_baseline):
        listing = '\n.\n..\ndesign-note\nrelease-note\n'
        def routed():
            sample('huginn_ls', '$h list demo files', listing + '/bin/ls exited with status 0\n', HUGINN)
            if resources(huginn('$s status'), 2) != huginn_baseline:
                raise RuntimeError('Huginn resources changed during tool dispatch')

        def direct():
            start_debug()
            initial = resources(exchange('mem') + exchange('ps'), 3)
            sample('shell_ls', 'ls /demo', listing + 'origin$ ', SHELL)
            sample('shell_args', 'args baseline', '\nARGC=2\n0=args\n1=baseline\norigin$ ', SHELL)
            if resources(exchange('mem') + exchange('ps'), 3) != initial:
                raise RuntimeError('Debug shell resources changed during tool dispatch')
            end_debug()

        paths = (routed, direct) if round % 2 == 0 else (direct, routed)
        record['tool_path_order'] = [path.__name__ for path in paths]
        for path in paths:
            path()
        sample('huginn_status', '$s status', 'processes=2 file_objects=0 file_refs=0 pipes=0\n', HUGINN)
        start_debug()
        initial = resources(exchange('mem') + exchange('ps'), 3)
        exchange('write /sequence ' + READ_WORDS)
        for _ in range(READ_LINES - 1):
            exchange('append /sequence ' + READ_WORDS)
        sample('shell_sequential_read', 'cat /sequence', '\n' + READ_DATA + 'origin$ ', SHELL)
        if resources(exchange('mem') + exchange('ps'), 3) != initial:
            raise RuntimeError('Debug shell resources changed during sequential read')
        end_debug()
        record['huginn_after'] = resources(huginn('$s status'), 2)
        if record['huginn_after'] != huginn_baseline:
            raise RuntimeError('Huginn resources changed after the baseline workload')

    try:
        wait(HUGINN)
        if baseline:
            record['latency_samples'].append(dict(operation='cold_boot', condition='fresh_vm',
                                                  ms=(time.monotonic()-boot_started)*1000))
            layout = re.search(rb'FORK image pages: allocated=(\d+) readonly=(\d+) shared=(\d+)', serial)
            if not layout:
                raise RuntimeError('missing initial fork page counts')
            record['fork_image'] = dict(zip(('allocated', 'readonly', 'shared'), map(int, layout.groups())))
        if (b'Starting disk /sbin/init as PID 1' not in serial
            or b'OriginOS user init: starting /bin/huginn' not in serial
            or b'ALL TESTS PASSED' not in serial or b'origin$ ' in serial or b'origin> ' in serial):
            raise RuntimeError('missing direct disk Huginn startup or baseline tests')
        record['checks'].append('cold boot directly to huginn>')
        huginn_baseline=resources(huginn('$s status',latency=None if baseline else 'seid.status'),2)
        if not baseline:
            record['latency_samples'][-1]['condition']='first_after_boot'
        record['huginn_baseline']=huginn_baseline
        if baseline:
            compare_tools(huginn_baseline)
            shutdown_decision('yes')
            record.update(passed=True, exit_code=p.returncode)
            return
        if round==0:
            catalog=huginn('$s capabilities')
            capabilities={
                'file.read mode=hugr via=command,plan effect=read-only args=/demo/PATH',
                'demo.list mode=hugr via=command,plan effect=read-only args=-',
                'debug.shell mode=seid via=command effect=interactive args=-',
                'memory.remember mode=seid via=command effect=persist args=SCOPE FIELD VALUE',
                'system.shutdown mode=seid via=command effect=power-off args=- confirm=required',
            }
            if not capabilities <= set(catalog.splitlines()):
                raise RuntimeError(f'missing declared capabilities: {catalog!r}')
            shutdown_decision('no')
            check_huginn_baseline('huginn_after_shutdown_cancel')
            release=huginn(RELEASE_NOTE,'\nOriginOS Huginn MVP release.\\x0A\n',latency='hugr.read')
            record['latency_samples'][-1]['condition']='first_after_boot'
            explicit=huginn('$hugr read /demo/release-note','\nOriginOS Huginn MVP release.\\x0A\n',latency='hugr.read')
            if release.split('\n',1)[1]!=explicit.split('\n',1)[1]:
                raise RuntimeError('release note aliases produced different output')
            huginn('help','$s/$seid status | debug shell')
            listing=huginn('$h list demo files','\n/bin/ls exited with status 0\n')
            if not {'release-note','design-note'} <= set(listing.splitlines()):
                raise RuntimeError(f'missing sample notes in /demo listing: {listing!r}')
            huginn('$h show the note','\nDEYFTH Which note? Use $h read with one of these paths:\n'
                                     '/demo/release-note\n/demo/design-note\n')
            huginn('$h read','DEYFTH Enter a file path')
            huginn('$h show /demo/../sbin/init','DUMBR Invalid path')
            huginn('$h read /demoevil/release-note','DUMBR Invalid path')
            huginn('$h read /demo//release-note','DUMBR Invalid path')
            huginn('$hugr read /demo/missing','/demo/missing: cannot open file')
            huginn('$s result','\naction=file.read outcome=failed stage=open bytes=0\n')
            huginn('$s result saved','\nDUMBR No valid saved operation result.\n')
            huginn('$o a math calculator','ERGI Cloud generation is unavailable.')
            huginn('$othr generate a note','ERGI Cloud generation is unavailable.')
            huginn('Huginn cursor insert and backspace', '\nOriginOS Huginn MVP release.\\x0A\n',
                   raw=b'$h show the release noe\x1b[Dx\x7ft\n')
            huginn('Huginn paste at cursor', '\nOriginOS Huginn MVP release.\\x0A\n',
                   raw=b'$h show the note\x1b[D\x1b[D\x1b[D\x1b[D\x1b[200~release\r\n\x1b[201~\n')
            huginn('long Huginn line','command too long',raw=b'x'*270+b'\n')
            huginn('Huginn edit after overflow', '$s/$seid status | debug shell', raw=b'hep\x1b[Dl\n')
            check_huginn_baseline('huginn_after_errors','$seid status',latency='seid.status')
        else:
            huginn('$s result','\nNo operation result in this session.\n')
            huginn('$s result saved','\naction=file.read outcome=partial stage=limit bytes=512\n')
            huginn(RELEASE_NOTE,'\nUpdated release\\x0A\n',latency='hugr.read')
            record['latency_samples'][-1]['condition']='first_after_boot'
        start_debug()
        exchange('help','producer | consumer')
        debug_mem=exchange('mem')
        base_free=int(re.search(r'(\d+) free pages',debug_mem).group(1))
        record['debug_baseline']=resources(debug_mem+exchange('ps'),3)
        if round==0:
            exchange('line editing','\nedited\n',raw=b'echo editx\x7fed\r\n')
            exchange('empty line',raw=b'\n')
            exchange('long line','command too long',True,raw=b'x'*270+b'\n')
            exchange('echo after-overflow','\nafter-overflow\n')
            exchange('echo a b c d','syntax:',True)
            exchange('args one two','ARGC=3\n0=args\n1=one\n2=two\n')
            exchange('mkdir /home')
            exchange('write /home/note alpha beta')
            exchange('append /home/note gamma')
            exchange('cat /home/note','alpha beta\ngamma\n')
            exchange('ls /home','\nnote\n')
            for _ in range(8):exchange('gen | check','STREAM640 OK')
            exchange('echo pipeline | cat','\npipeline\n')
            exchange('write /home/bad invalid')
            exchange('/home/bad','cannot execute program',True)
            exchange('missing-command','cannot execute program',True)
            exchange('fault','exited with status -15',True)
            exchange('echo survived','\nsurvived\n')
            exchange('orphan')
            # Allow the adopted sleeping child to exit and init to reap it.
            time.sleep(.2)
            exchange('ps','processes=3 file_objects=0 file_refs=0 pipes=0')
            final=exchange('mem');final_free=int(re.search(r'(\d+) free pages',final).group(1))
            if final_free!=base_free:raise RuntimeError(f'page leak: {base_free} -> {final_free}')
            exchange('write /demo/release-note Updated release')
            exchange('write /demo/new-note New entry')
            for _ in range(9):
                exchange('append /demo/long-note '+ 'x'*59)
            exchange('append /demo/long-note past-display-limit')
            end_debug()
            huginn(RELEASE_NOTE,'\nUpdated release\\x0A\n',latency='hugr.read')
            huginn('$hugr read /demo/release-note','\nUpdated release\\x0A\n',latency='hugr.read')
            listing=huginn('$h list demo files','\n/bin/ls exited with status 0\n')
            if not {'new-note','long-note'} <= set(listing.splitlines()):
                raise RuntimeError(f'missing changed entries in /demo listing: {listing!r}')
            bounded=huginn('$h read /demo/long-note','\n[output truncated]\n')
            if ('x'*59+r'\x0A')*8+'x'*32 not in bounded or 'past-display-limit' in bounded:
                raise RuntimeError('wrong file preview boundary')
            huginn('$s result','\naction=file.read outcome=partial stage=limit bytes=512\n')
            huginn('$s result save','\nOperation result saved.\n')
            for _ in range(5):
                huginn(RELEASE_NOTE,'\nUpdated release\\x0A\n',latency='hugr.read')
                check_huginn_baseline('huginn_after_debug_and_dispatch',latency='seid.status')
            offset=len(serial)
            send(b'$s restart session\n')
            wait('init: Huginn stopped; restarting',offset)
            wait(HUGINN,offset)
            record['checks'].append('Explicit Huginn session restart by PID 1')
            check_huginn_baseline('huginn_after_restart')
            huginn(RELEASE_NOTE,'\nUpdated release\\x0A\n')
            start_debug('$seid debug shell')
            exchange('echo restarted','\nrestarted\n')
            end_debug()
            check_huginn_baseline('huginn_before_power_cut')
            # Abrupt power loss after successful file writes, no guest shutdown.
            p.kill();p.wait(timeout=10);record['power_cut']=True
        else:
            exchange('cat /home/note','alpha beta\ngamma\n')
            exchange('gen | check','STREAM640 OK')
            exchange('rm /home/bad');exchange('rm /home/note');exchange('rm /home')
            exchange('cat /home/note','cannot open file',True)
            exchange('echo recovered','\nrecovered\n')
            exchange('rm /bin/ls')
            end_debug()
            huginn('$h list demo files','\n/bin/ls: cannot execute program\n/bin/ls exited with status 127\n')
            huginn('$s result','\naction=demo.list outcome=failed stage=exit status=127\n')
            huginn('$s result saved','\naction=file.read outcome=partial stage=limit bytes=512\n')
            check_huginn_baseline('huginn_after_failed_exec')
            shutdown_decision('yes')
        record['passed']=True;record['exit_code']=p.returncode
    except Exception as error:
        record['error']=str(error)
        raise
    finally:
        if p.poll() is None:p.kill();p.wait()
        selector.close()
        name = 'kernel-baseline' if baseline else 'kernel-accept'
        (build/f'{name}-{round}.log').write_bytes(serial)

def summarize(report):
    latency={}
    for operation in ('seid.status','hugr.read'):
        latency[operation]={}
        for condition in ('first_after_boot','warm'):
            values=sorted(sample['ms'] for run in report['runs'] for sample in run['latency_samples']
                          if sample['operation']==operation and sample['condition']==condition)
            latency[operation][condition]=dict(samples=len(values),
                                              median_ms=(values[(len(values)-1)//2]+values[len(values)//2])/2,
                                              p95_ms=values[math.ceil(len(values)*.95)-1])
    report['latency_ms']=latency
    report['latency_endpoints']={'seid.status':'next prompt','hugr.read':'first completed file preview'}
    report['sampled_page_pool_peak_pages']=max(run[name]['total_pages']-run[name]['free_pages']
                                             for run in report['runs']
                                             for name in ('huginn_baseline','debug_baseline'))


def run_baseline(report):
    report['host'] = {'kernel': os.uname().release, 'machine': os.uname().machine,
                      'logical_cpus': os.cpu_count()}
    report['qemu']['version'] = subprocess.check_output(
        ['bash', '-c', 'source scripts/env.sh; exec "$QEMU" --version'], text=True
    ).splitlines()[0]
    report['conditions'] = {
        'fresh_vm': 'Before starting run.sh to the first Huginn prompt; fresh template copy, host cache left intact.',
        'warm': 'Before sending the command to the next prompt; one untimed request per workload and VM.',
        'read': 'Fresh file seeded in the guest outside timing; includes cat fork/exec/wait and UART transfer.',
    }
    report['read_fixture'] = {'bytes': len(READ_DATA), 'sha256': hashlib.sha256(READ_DATA.encode()).hexdigest()}
    with tempfile.TemporaryDirectory(prefix='origin-baseline-') as temp:
        for trial in range(BASELINE_BOOTS):
            disk = Path(temp) / f'trial-{trial}.img'
            shutil.copyfile(build/'rootfs-base.img', disk)
            boot(trial, disk, report, baseline=True)
            disk.unlink()
    groups = {}
    for run in report['runs']:
        for sample in run['latency_samples']:
            groups.setdefault(sample['operation'], []).append(sample['ms'])
    summary = {}
    for operation, values in groups.items():
        values.sort()
        count = len(values)
        median = (values[(count-1)//2] + values[count//2]) / 2
        summary[operation] = dict(samples=count, median_ms=median, p95_ms=values[math.ceil(count*.95)-1])
    read = summary['shell_sequential_read']
    read['median_transfer_mib_per_s'] = len(READ_DATA) / (1024**2) / (read['median_ms'] / 1000)
    report['summary'] = summary
    report['fork_image'] = report['runs'][0]['fork_image']
    if any(run['fork_image'] != report['fork_image'] for run in report['runs']):
        raise RuntimeError('initial fork page counts differed across the five boots')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--baseline', action='store_true', help='sample repeated boots and matched local tools')
    args = parser.parse_args()
    os.chdir(ROOT)
    template = build/'rootfs-base.img'
    report = {
        'passed': False, 'runs': [],
        'kernel_sha256': hashlib.sha256((build/'kernel.elf').read_bytes()).hexdigest(),
        'rootfs_sha256': hashlib.sha256(template.read_bytes()).hexdigest(),
        'qemu': {'machine': 'virt', 'memory_mib': 128, 'harts': 1},
        'image_bytes': template.stat().st_size,
        'huginn_elf_bytes': (build/'program-huginn.elf').stat().st_size,
    }
    name = 'kernel-baseline' if args.baseline else 'kernel-accept'
    try:
        if args.baseline:
            run_baseline(report)
            print('PASS QEMU baseline: five boots, matched tool dispatch, fork/exec/wait, status and sequential read')
        else:
            disk = build/'accept-rootfs.img'
            shutil.copyfile(template, disk)
            boot(0, disk, report)
            boot(1, disk, report)
            summarize(report)
            print('PASS usable kernel: disk Huginn, file read and program dispatch, debug shell and pipes, '
                  'init adoption/restart, steady-state resources, power-cut persistence')
        report['passed'] = True
    finally:
        (build/f'{name}.json').write_text(json.dumps(report, indent=2)+'\n')


if __name__ == '__main__':
    main()
