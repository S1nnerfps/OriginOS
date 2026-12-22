#!/usr/bin/env python3
import json
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
tools = Path.home() / 'originos-tools'
os.environ['PATH'] = f'{tools}/go/bin:{tools}/tinygo/bin:' + os.environ['PATH']
os.environ['GOFLAGS'] = '-buildvcs=false'
os.environ['GOTOOLCHAIN'] = 'local'
os.environ['GOPROXY'] = 'off'
tinygo = shutil.which('tinygo')
if not tinygo:
    raise SystemExit('Install TinyGo 0.40.1 and Go 1.25.4 first')
tgroot = Path(subprocess.check_output([tinygo, 'env', 'TINYGOROOT'], text=True).strip())
shutil.copyfile(ROOT / 'runtime/runtime_originos.go', tgroot / 'src/runtime/runtime_originos.go')
target = json.loads((ROOT / 'targets/origin-riscv64.json').read_text())
target['linkerscript'] = os.path.relpath(ROOT / 'targets/kernel.ld', tgroot)
target['extra-files'] += [os.path.relpath(ROOT / name, tgroot) for name in ('arch/riscv64/boot.S', 'arch/riscv64/platform.S', 'arch/riscv64/timer.S')]
(ROOT / 'build').mkdir(exist_ok=True)
# Build real independent ET_EXEC files with the LLVM tools already bundled in
# the pinned TinyGo binary. No host cross-binutils dependency is introduced.
user_images = {}
image_assembly = ['.section .rodata.origin_elf_images,"a"']
user_library = ROOT / 'build/user-syscall.o'
user_runtime = ROOT / 'build/user-runtime.o'
subprocess.run([tinygo, 'clang', '--target=riscv64-unknown-none-elf',
                '-march=rv64imac_zicsr_zifencei', '-mabi=lp64', '-mno-relax',
                '-mcmodel=medany', '-msmall-data-limit=0', '-ffreestanding', '-fno-builtin', '-Os',
                '-c', str(ROOT / 'user/runtime.c'), '-o', str(user_runtime)], check=True)
subprocess.run([tinygo, 'clang', '--target=riscv64-unknown-none-elf',
                '-march=rv64imac_zicsr_zifencei', '-mabi=lp64', '-mno-relax',
                '-c', str(ROOT / 'user/syscall.S'), '-o', str(user_library)], check=True)
for name in ('first', 'second', 'fork', 'pipe', 'reader', 'files'):
    obj = ROOT / 'build' / f'user-{name}.o'
    executable = ROOT / 'build' / f'user-{name}.elf'
    source = ROOT / 'user' / f'exec_{name}.S'
    if name == 'files':
        source = ROOT / 'user' / f'exec_{name}.c'
    subprocess.run([tinygo, 'clang', '--target=riscv64-unknown-none-elf',
                    '-march=rv64imac_zicsr_zifencei', '-mabi=lp64', '-mno-relax',
                    '-mcmodel=medany', '-msmall-data-limit=0', '-ffreestanding', '-fno-builtin', '-fno-stack-protector', '-Os',
                    '-c', str(source), '-o', str(obj)], check=True)
    subprocess.run([tinygo, 'ld.lld', '-m', 'elf64lriscv', '--no-relax',
                    '-T', str(ROOT / 'user/user.ld'), '-o', str(executable), str(obj), str(user_library), str(user_runtime)], check=True)
    quoted_path = str(executable).replace('\\', '\\\\').replace('"', '\\"')
    digest = hashlib.sha256(executable.read_bytes()).hexdigest()
    # TinyGo's assembly cache does not track .incbin's transitive inputs. Put
    # each payload digest in the source itself to invalidate stale objects.
    image_assembly += [f'.ascii "{digest}"', '.balign 8', f'.global origin_elf_{name}_start',
                       f'origin_elf_{name}_start:', f'.incbin "{quoted_path}"',
                       f'.global origin_elf_{name}_end', f'origin_elf_{name}_end:']
    user_images[name] = {'bytes': executable.stat().st_size,
                         'sha256': digest}
image_source = ROOT / 'build/user-images.S'

# Production programs are disk files, deliberately not embedded kernel payloads.
programs = {}
start = ROOT / 'build/program-start.o'
subprocess.run([tinygo, 'clang', '--target=riscv64-unknown-none-elf',
                '-march=rv64imac_zicsr_zifencei', '-mabi=lp64', '-mno-relax',
                '-c', str(ROOT / 'programs/start.S'), '-o', str(start)], check=True)
for name in ('init', 'huginn', 'sh', 'tools', 'display'):
    obj = ROOT / 'build' / f'program-{name}.o'
    executable = ROOT / 'build' / f'program-{name}.elf'
    subprocess.run([tinygo, 'clang', '--target=riscv64-unknown-none-elf',
                    '-march=rv64imac_zicsr_zifencei', '-mabi=lp64', '-mno-relax',
                    '-mcmodel=medany', '-msmall-data-limit=0', '-ffreestanding',
                    '-fno-builtin', '-fno-stack-protector', '-Os', '-Wall', '-Wextra',
                    '-c', str(ROOT / 'programs' / f'{name}.c'), '-o', str(obj)], check=True)
    subprocess.run([tinygo, 'ld.lld', '-m', 'elf64lriscv', '--no-relax',
                    '-T', str(ROOT / 'programs/program.ld'), '-o', str(executable),
                    str(start), str(obj), str(user_library), str(user_runtime)], check=True)
    programs[name] = {'bytes': executable.stat().st_size,
                      'sha256': hashlib.sha256(executable.read_bytes()).hexdigest()}
    if name in ('init', 'huginn'):
        quoted_path = str(executable).replace('\\', '\\\\').replace('"', '\\"')
        image_assembly += [f'.ascii "{programs[name]["sha256"]}"', '.balign 8',
                           f'.global relay_{name}_start', f'relay_{name}_start:',
                           f'.incbin "{quoted_path}"',
                           f'.global relay_{name}_end', f'relay_{name}_end:']
image_source.write_text('\n'.join(image_assembly) + '\n')

imports = ['/sbin/init=build/program-init.elf', '/bin/huginn=build/program-huginn.elf',
           '/bin/sh=build/program-sh.elf',
           '/bin/display=build/program-display.elf',
           '/demo/release-note=programs/demo/release-note.txt',
           '/demo/design-note=programs/demo/design-note.txt',
           '/bin/files=build/user-files.elf']
for name in ('ls', 'cat', 'echo', 'write', 'append', 'mkdir', 'rm', 'args', 'gen', 'check', 'fault', 'orphan', 'relay-check'):
    imports.append(f'/bin/{name}=build/program-tools.elf')
# Rebuild the disposable template atomically; keep the user's persistent disk.
old_template = ROOT / 'build/rootfs-base.img'
old_template_digest = hashlib.sha256(old_template.read_bytes()).digest() if old_template.exists() else None
with tempfile.TemporaryDirectory(prefix='rootfs-', dir=ROOT / 'build') as temp:
    image = Path(temp) / 'rootfs.img'
    command = ['go', 'run', './cmd/mkfs', '-image', str(image)]
    for entry in imports:
        command += ['-add', entry]
    manifest = subprocess.check_output(command, text=True)
    os.replace(image, ROOT / 'build/rootfs-base.img')
(ROOT / 'build/rootfs-manifest.txt').write_text(manifest)
live_disk = ROOT / 'build/originfs.img'
if os.environ.get('ORIGIN_PRESERVE_DISK') == '1':
    print('Skipped live disk initialization and refresh')
elif not live_disk.exists():
    shutil.copyfile(ROOT / 'build/rootfs-base.img', live_disk)
elif old_template_digest is not None and hashlib.sha256(live_disk.read_bytes()).digest() == old_template_digest:
    # An untouched previous seed contains no user changes and can be refreshed.
    shutil.copyfile(ROOT / 'build/rootfs-base.img', live_disk)
    print('Refreshed untouched boot seed build/originfs.img')
else:
    print('Preserved existing build/originfs.img; fresh template: build/rootfs-base.img')
target['extra-files'].append(os.path.relpath(image_source, tgroot))
config = ROOT / 'build/target.json'
config.write_text(json.dumps(target, indent=2))
subprocess.run([tinygo, 'build', '-target', str(config), '-o', 'build/kernel.elf', './kernel'], check=True)
binary = ROOT / 'build/kernel.elf'
kernel_bytes = binary.read_bytes()
for name in user_images:
    if (ROOT / 'build' / f'user-{name}.elf').read_bytes() not in kernel_bytes:
        raise RuntimeError(f'kernel ELF contains a stale or missing user-{name}.elf payload')
for name in ('init', 'huginn'):
    if (ROOT / 'build' / f'program-{name}.elf').read_bytes() not in kernel_bytes:
        raise RuntimeError(f'kernel ELF contains a stale or missing relay reference for {name}')
info = {
    'go': subprocess.check_output(['go', 'version'], text=True).strip(),
    'tinygo': subprocess.check_output([tinygo, 'version'], text=True).strip(),
    'kernel_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
    'kernel_bytes': binary.stat().st_size,
    'target': target,
    'user_images': user_images,
    'programs': programs,
    'rootfs_sha256': hashlib.sha256((ROOT / 'build/rootfs-base.img').read_bytes()).hexdigest(),
}
(ROOT / 'build/build-info.json').write_text(json.dumps(info, indent=2) + '\n')
print('Built build/kernel.elf')
