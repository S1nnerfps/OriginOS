"""Recompute the published timing table using only Python's standard library."""
import json
from math import ceil, isfinite
from pathlib import Path
from statistics import median

HERE = Path(__file__).resolve().parent
data = json.loads((HERE / 'results.json').read_bytes())
groups = {
    'baseline': (5, {'cold_boot': 1, 'huginn_ls': 8, 'shell_ls': 8,
                     'shell_args': 8, 'huginn_status': 8, 'shell_sequential_read': 8}),
    'local': (6, {'huginn_read': 10, 'shell_cat': 10, 'pipe': 10}),
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def main():
    print('Measured build:', data['revision'])
    f = data['functions']
    require(len(f['smoke']) == 19 and all(x['passed'] for x in f['smoke']), 'smoke tests')
    dtb = f['dtb']
    require(dtb['arena_start'] >= dtb['reserved_start'] + dtb['reserved_size'], 'reserved RAM')
    require(len(f['file_boots']) == 2 and all(x['passed'] and x['exit_code'] == 0
                                            for x in f['file_boots']), 'file and TTY boots')
    first, second = f['kernel']
    require(first['power_cut'] and first['exit_code'] == -9 and second['exit_code'] == 0, 'reboot')
    for r, n, pipes in [(first, 92, 8), (second, 23, 1)]:
        require(r['passed'] and len(r['checks']) == n and r['checks'].count('gen | check') == pipes,
                'guest operations')
    require(f['relay']['proxy_calls'] == 18 and f['display']['edited_title'] == 'calc2', 'relay')
    require(f['display']['resources']['before'] == f['display']['resources']['after'], 'display')
    clock = f['clock']
    require(clock['rejected_without_replacement'] == 11 and clock['rejected_before_first_window']
            and clock['browser']['guest_pause_and_resume'] and clock['browser']['expired'], 'clock')
    require(f['recovery']['backup']['restored_boot'] and len(f['faults']) == 5, 'recovery')
    print(f'{"operation":24} {"n":>4} {"median/ms":>11} {"P95/ms":>11}')
    for name, (boots, counts) in groups.items():
        runs = data[name]
        require(len(runs) == boots, name + ': incomplete runs')
        order = ['routed', 'direct'] if name == 'baseline' else ['huginn_read', 'shell_cat']
        for i, run in enumerate(runs):
            require(run['order'] == (order if i % 2 == 0 else order[::-1]), 'unexpected order')
            require(run['before'] == run['after'], 'resources changed')
            require(set(run['ms']) == set(counts), 'unexpected workloads')
            for key, n in counts.items():
                values = run['ms'][key]
                require(len(values) == n and all(isfinite(v) and v > 0 for v in values), key)
        for key in counts:
            values = sorted(t for r in runs for t in r['ms'][key])
            p95 = values[ceil(.95 * len(values)) - 1]
            print(f'{key:24} {len(values):4d} {median(values):11.3f} {p95:11.3f}')
            if key == 'shell_sequential_read':
                print('16 KiB / median = %.3f MiB/s' % (1000 / 64 / median(values)))
    for r in data['local']:
        print('Huginn / cat: %.3f / %.3f ms, shell pages: %d' % (
            median(r['ms']['huginn_read']), median(r['ms']['shell_cat']),
            r['before']['free_pages'] - r['shell']['free_pages']))


if __name__ == '__main__':
    main()
