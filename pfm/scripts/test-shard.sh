#!/usr/bin/env bash
# Split slow Go packages across processes and present one go test JSON stream.
#   test-shard.sh run  --out F [--history H] [--jail] -- GO-TEST-FLAGS   run, merge, record the CPU load beside F (F.load);
#       the pfm and mock-engine binaries the tests drive are built first, both at once, into a temp dir the run
#       removes; the history H also orders the unsharded packages, longest first. --jail runs the jail tests alone,
#       by the names scripts/jailtests lists: a package without one is left out, a listed test that never started
#       fails its package (SHARD-LOST), and a listing that fails or is empty ends the run before any test, exit 2
#   test-shard.sh plan --out F [--history H]                    print the shard plan
#   test-shard.sh merge --out F STREAM...                       merge shard streams
#   test-shard.sh sample --out F.load                           record the CPU load alone (what `run` records
#       beside its stream) until SIGTERM or SIGINT: a header, a row every 0.5 s, one final row; for a run
#       this script does not drive, such as the e2e suite
set -euo pipefail
export PFM_SHARD_MODULE="$(cd "$(dirname "$0")/.." && pwd)"
. "$PFM_SHARD_MODULE/../infra/fence/shared.sh"
fence_config_values || exit 2
exec python3 - "$@" <<'PY'
import argparse
import json
import os
import re
import shlex
import signal
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from collections import defaultdict
from pathlib import Path

MODULE = Path(os.environ['PFM_SHARD_MODULE'])
PREFIX = 'github.com/rezzminator/professor/pfm/'
# Clean plain go test ./... took 75.7 s: cmd/pfm took 55.7 s; no other package exceeded 22 s.
# History-run medians: three shards 43.8 s, five 43.3 s;
# four measured 39.2 s then 43.7 s under varying host load.
# internal/update: 11.9 s alone, nearly all of it ~45 serial Run calls (package-var seams).
SHARDS = {
    PREFIX + 'cmd/pfm': int(os.environ['PFM_FENCE_SHARDS_CMD']),
    PREFIX + 'internal/update': int(os.environ['PFM_FENCE_SHARDS_UPDATE']),
}
TERMINALS = {'pass', 'fail', 'skip'}


def error(message, code=2):
    print('test-shard: ' + message, file=sys.stderr)
    raise SystemExit(code)


def output_ready(path):
    parent = Path(path).parent
    try:
        with tempfile.NamedTemporaryFile(dir=parent):
            pass
    except OSError as exc:
        error(f'--out {path} is not writable: {exc}')


def history_tests(path):
    if not path:
        return None
    try:
        with open(path, encoding='utf-8') as stream:
            events = [json.loads(line) for line in stream if line.strip()]
    except (OSError, ValueError):
        return None
    result = defaultdict(dict)
    for event in events:
        name = event.get('Test', '')
        if event.get('Action') in TERMINALS and name and '/' not in name and isinstance(event.get('Elapsed'), (float, int)):
            result[event.get('Package', '')][name] = float(event['Elapsed'])
    return result if any(result.values()) else None


def package_elapsed(path):
    """Each package's Elapsed from its terminal event (no Test field) in the history stream at path.

    Empty when there is no history or it cannot be read: callers keep the go list order.
    """
    if not path:
        return {}
    result = {}
    try:
        with open(path, encoding='utf-8') as stream:
            for line in stream:
                if not line.strip():
                    continue
                event = json.loads(line)
                if event.get('Action') in TERMINALS and not event.get('Test') and event.get('Package') \
                        and isinstance(event.get('Elapsed'), (float, int)):
                    result[event['Package']] = float(event['Elapsed'])
    except (OSError, ValueError):
        return {}
    return result


def longest_first(packages, elapsed):
    """Packages with no history first, in the order given, then the rest longest first; ties keep the order given."""
    return [package for _, package in sorted(
        enumerate(packages),
        key=lambda item: (item[1] in elapsed, -elapsed.get(item[1], 0.0), item[0]))]


def package_list():
    proc = subprocess.run(['go', 'list', './...'], cwd=MODULE, text=True, capture_output=True)
    if proc.returncode:
        error(f'go list package ./... failed: {proc.stderr.strip() or proc.stdout.strip()}')
    packages = [line.strip() for line in proc.stdout.splitlines() if line.strip()]
    if not packages:
        error('go list package ./... returned no packages')
    return packages


def shard_counts(packages):
    return {package: SHARDS.get(package, 1) for package in packages}


def package_dir(package):
    return MODULE / package.removeprefix(PREFIX)


def list_tests(package, binary, env=None):
    proc = subprocess.run([binary, '-test.list', '.*'], cwd=package_dir(package), env=env, text=True, capture_output=True)
    if proc.returncode:
        error(f'listing package {package} failed: {proc.stderr.strip() or proc.stdout.strip()}')
    names = []
    for line in proc.stdout.splitlines():
        name = line.strip()
        if re.fullmatch(r'(?:Test|Fuzz|Example)[A-Za-z0-9_]*', name):
            names.append(name)
    return names


def jail_tests(packages):
    """{package: its jail tests}, a package without one left out: an empty name list would run every test."""
    directories = {str(package_dir(package)): package for package in packages}
    proc = subprocess.run(['go', 'run', './scripts/jailtests', *directories], cwd=MODULE, text=True, capture_output=True)
    if proc.returncode:
        error(f'scripts/jailtests could not list the jail tests: {proc.stderr.strip() or proc.stdout.strip()}')
    tests = {}
    for line in proc.stdout.splitlines():
        directory, _, name = line.partition('\t')
        if directory not in directories or not name:
            error(f'scripts/jailtests answered no jail test row: {line!r}')
        tests.setdefault(directories[directory], []).append(name)
    if not tests:
        error('scripts/jailtests listed no jail test in any package')
    return tests


def exactly(names):
    return '^(' + '|'.join(re.escape(name) for name in names) + ')$' if names else '^$'


def write_jail_exec(directory, tests):
    """The go test -exec wrapper that runs each package's binary on that package's own names in tests."""
    for package, names in tests.items():
        pattern = directory / 'jail' / package.removeprefix(PREFIX) / 'names'
        pattern.parent.mkdir(parents=True, exist_ok=True)
        pattern.write_text(exactly(names), encoding='utf-8')
    wrapper = directory / 'jail-exec'
    wrapper.write_text(f"""#!/bin/sh
here=$(pwd -P)
names=$(cat {shlex.quote(str(directory / 'jail'))}"/${{here#"$PFM_SHARD_MODULE"/}}/names") && [ -n "$names" ] ||
  {{ echo "test-shard: no jail test list for $here" >&2; exit 2; }}
binary=$1; shift
exec "$binary" "-test.run=$names" "$@"
""", encoding='utf-8')
    wrapper.chmod(0o755)
    return shlex.quote(str(wrapper))


# pfm's own compile flags in the ambient GOFLAGS, the one element pfm/internal/testjail/gobuild.go hands on too.
PFM_GCFLAGS = re.compile(r"(?<!\S)'-gcflags=github\.com/rezzminator/professor/pfm/\.\.\.=[^']*'")


def split_flags(flags):
    values = {'-p', '-parallel', '-timeout', '-cpu', '-tags', '-count'}
    booleans = {'-short', '-failfast', '-race'}
    accepted = values | booleans
    build = []
    binary = []
    index = 0
    while index < len(flags):
        flag = flags[index]
        name, equals, value = flag.partition('=')
        if name not in accepted:
            error(f'unsupported go test flag {flag}')
        if name in values and not equals:
            if index + 1 >= len(flags) or flags[index + 1].startswith('-'):
                error(f'go test flag {name} needs a value')
            index += 1
            value = flags[index]
        elif name in booleans and not equals and index + 1 < len(flags) and flags[index + 1] in ('true', 'false'):
            index += 1
            value = flags[index]
        elif name in booleans and not equals:
            value = None
        if name == '-race':
            build.append(name + (('=' + value) if value is not None else ''))
        elif name == '-tags':
            build.extend([name, value])
        if name in ('-parallel', '-short', '-failfast', '-cpu', '-timeout'):
            binary.append('-test.' + name[1:] + (('=' + value) if value is not None else ''))
        index += 1
    return build, binary


def assignments(names, count, weights):
    shards = [[] for _ in range(count)]
    costs = [0.0] * count
    median = statistics.median(weights.values()) if weights else 1.0
    if weights:
        order = sorted(enumerate(names), key=lambda item: (-weights.get(item[1], median), item[0]))
    else:
        order = list(enumerate(names))
    for index, name in order:
        weight = weights.get(name, median)
        shard = min(range(count), key=lambda n: (costs[n], n)) if weights else index % count
        shards[shard].append(name)
        costs[shard] += weight
    return shards, costs


def read_stream(path, expected_package=None):
    events = []
    builds = []
    try:
        with open(path, 'rb') as stream:
            for raw in stream:
                if not raw.strip():
                    continue
                event = json.loads(raw)
                package = event.get('Package')
                if not package and event.get('ImportPath') and str(event.get('Action', '')).startswith('build-'):
                    # A compile failure is reported by ImportPath, never Package.
                    builds.append((raw, event))
                    continue
                if not package or (expected_package and package != expected_package):
                    raise ValueError(f'unexpected package {package!r}')
                events.append((raw, event))
    except (OSError, UnicodeError, ValueError) as exc:
        error(f'unreadable shard stream {path}: {exc}', 1)
    return events, builds


def merged_streams(streams, out, expected=None, named=None):
    # streams: (path, package-or-None), in the desired output order. expected: the tests each sharded package's
    # shards must start between them; named: those of a package the one go test ran.
    groups = defaultdict(list)
    order = []
    ordered_entries = []
    build_entries = {}
    for path, package_hint in streams:
        entries, builds = read_stream(path, package_hint)
        ordered_entries.append(entries)
        # Keep older go test -json build events once when merging captured streams.
        build_entries.update((raw, event) for raw, event in builds if raw not in build_entries)
        packages = {entry.get('Package') for _, entry in entries}
        if package_hint:
            packages.add(package_hint)
        if not packages:
            error(f'shard stream {path} has no package events', 1)
        for package in packages:
            if package not in groups:
                order.append(package)
            groups[package].append([(raw, event) for raw, event in entries if event.get('Package') == package])

    sharded = {package for package, pieces in groups.items() if len(pieces) > 1}
    if expected:
        sharded.update(expected)
    # A package that failed says why itself; one that passed without a test it was named is failed here.
    expected = dict(expected or {})
    for package, names in (named or {}).items():
        events = [event for piece in groups.get(package, []) for _, event in piece]
        ran = {event['Test'].split('/')[0] for event in events if event.get('Test') and event.get('Action') == 'run'}
        if any(event.get('Action') == 'pass' and not event.get('Test') for event in events) \
                and any(name.startswith(('Test', 'Fuzz')) and name not in ran for name in names):
            sharded.add(package)
            expected[package] = names
    failed = False
    with open(out, 'wb') as output:
        for raw, event in build_entries.items():
            output.write(raw)
            failed |= event.get('Action') == 'build-fail'
        # Keep the unsharded process's original interleaving and bytes.
        for entries in ordered_entries:
            for raw, event in entries:
                if event['Package'] not in sharded:
                    output.write(raw)
        for package in order:
            pieces = groups[package]
            if package not in sharded:
                terminals = [event for _, event in pieces[0] if not event.get('Test') and event.get('Action') in TERMINALS]
                if len(terminals) != 1 or terminals[0]['Action'] == 'fail' or any(event.get('Action') == 'fail' for _, event in pieces[0]):
                    failed = True
                continue

            terminals = []
            latest_time = ''
            ran = set()
            shard_failed = False
            for piece in pieces:
                shard_terminals = []
                for raw, event in piece:
                    latest_time = max(latest_time, event.get('Time', ''))
                    if event.get('Test') and event.get('Action') == 'run':
                        ran.add(event['Test'].split('/')[0])
                    if event.get('Action') == 'fail':
                        shard_failed = True
                    if not event.get('Test') and event.get('Action') in TERMINALS:
                        shard_terminals.append(event)
                    else:
                        output.write(raw)
                if len(shard_terminals) != 1:
                    shard_failed = True
                terminals.extend(shard_terminals)
            missing = [name for name in expected.get(package, ()) if name.startswith(('Test', 'Fuzz')) and name not in ran]
            for name in missing:
                output.write(json.dumps({'Time': latest_time, 'Action': 'output', 'Package': package, 'Output': f'SHARD-LOST {name}\n'}, separators=(',', ':')).encode() + b'\n')
            action = 'fail' if shard_failed or missing else 'pass'
            failed |= action == 'fail'
            terminal_time = max((event.get('Time', '') for event in terminals), default=latest_time)
            elapsed = max((event.get('Elapsed', 0) for event in terminals), default=0)
            output.write(json.dumps({'Time': terminal_time, 'Action': action, 'Package': package, 'Elapsed': elapsed}, separators=(',', ':')).encode() + b'\n')
    return 1 if failed else 0


class LoadRecord:
    """The CPU-load record of one run: a header, a row every 0.5 s, a final row at the end.

    Sample times rise on the monotonic clock from one wall-clock anchor: a VM
    clock correction can step time.time() back between two samples. A value
    the host cannot give is one UNAVAILABLE row, its reason, and sampling stops;
    a record that cannot be written is named on stderr once and left as it is.
    """

    def __init__(self, path):
        self.path = path
        self.stop_sampling = threading.Event()
        self.sampling = None
        self.record = None
        self.record_error = False
        self.wall_anchor, self.mono_anchor = time.time(), time.monotonic()
        self.proc_stat = Path(os.environ.get('PFM_TEST_SHARD_PROC_STAT', '/proc/stat'))
        self.cpu_stat = Path(os.environ.get('PFM_TEST_SHARD_CPU_STAT', '/sys/fs/cgroup/cpu.stat'))

    def write_record(self, line):
        if self.record is None or self.record_error:
            return False
        try:
            self.record.write(line + '\n')
            self.record.flush()
            return True
        except OSError as exc:
            print(f'test-shard: load record {self.path}: {exc}', file=sys.stderr)
            self.record_error = True
            return False

    def sample(self):
        try:
            lines = self.proc_stat.read_text(encoding='utf-8').splitlines()
            total = next((line for line in lines if line.startswith('cpu ')), None)
            cpus = sum(bool(re.match(r'cpu[0-9]+ ', line)) for line in lines)
            if total is None or cpus < 1:
                raise ValueError('missing cpu aggregate or cpuN rows')
            fields = total.split()
            if len(fields) < 9:
                raise ValueError('cpu aggregate has too few fields')
            busy = sum(int(fields[index]) for index in (1, 2, 3, 6, 7, 8)) / os.sysconf('SC_CLK_TCK')
        except (OSError, UnicodeError, ValueError) as exc:
            self.write_record(f'UNAVAILABLE\t{self.proc_stat}: {exc}')
            self.stop_sampling.set()
            return
        try:
            values = self.cpu_stat.read_text(encoding='utf-8').splitlines()
            usage = [line.split() for line in values if line.startswith('usage_usec ')]
            if len(usage) != 1 or len(usage[0]) != 2:
                raise ValueError('missing or malformed usage_usec')
            own = int(usage[0][1]) / 1e6
        except (OSError, UnicodeError, ValueError) as exc:
            self.write_record(f'UNAVAILABLE\t{self.cpu_stat}: {exc}')
            self.stop_sampling.set()
            return
        epoch = self.wall_anchor + (time.monotonic() - self.mono_anchor)
        if not self.write_record(f'{epoch:.6f}\t{busy:.6f}\t{own:.6f}\t{cpus}'):
            self.stop_sampling.set()

    def sample_loop(self):
        while not self.stop_sampling.wait(float(os.environ['SAMPLER_INTERVAL_S'])):
            self.sample()

    def start(self):
        """Open the record, write its header and first row, sample on; False when it could not be opened or written."""
        try:
            self.record = self.path.open('w', encoding='utf-8')
        except OSError as exc:
            print(f'test-shard: load record {self.path}: {exc}', file=sys.stderr)
            return False
        if not self.write_record('epoch_s\tvm_busy_s\town_s\tcpus'):
            return False
        self.sample()
        if not self.stop_sampling.is_set():
            self.sampling = threading.Thread(target=self.sample_loop, daemon=True)
            self.sampling.start()
        return True

    def finish(self):
        """Stop sampling, write the final row when sampling ran to the end, close the record."""
        sampled_to_end = not self.stop_sampling.is_set()
        self.stop_sampling.set()
        if self.sampling is not None:
            self.sampling.join()
        if self.record is not None:
            if sampled_to_end and not self.record_error:
                self.sample()
            try:
                self.record.close()
            except OSError as exc:
                if not self.record_error:
                    print(f'test-shard: load record {self.path}: {exc}', file=sys.stderr)


def sample_until_stopped(path):
    stop = threading.Event()
    for number in (signal.SIGTERM, signal.SIGINT):
        signal.signal(number, lambda *_: stop.set())
    load = LoadRecord(path)
    if not load.start():
        load.finish()
        return 2
    stop.wait()
    load.finish()
    return 2 if load.record_error else 0


def command_args():
    parser = argparse.ArgumentParser(prog='test-shard.sh')
    sub = parser.add_subparsers(dest='mode', required=True)
    for mode in ('run', 'plan', 'merge', 'sample'):
        cmd = sub.add_parser(mode)
        cmd.add_argument('--out', required=True)
        if mode in ('run', 'plan'):
            cmd.add_argument('--history')
        if mode == 'run':
            cmd.add_argument('--jail', action='store_true')
        if mode == 'merge':
            cmd.add_argument('streams', nargs='+')
    args, flags = parser.parse_known_args()
    if args.mode == 'run':
        if not flags or flags[0] != '--':
            error('run needs -- before go test flags')
        args.flags = flags[1:]
        args.build_flags, args.binary_flags = split_flags(args.flags)
    elif flags:
        error(f'unrecognized arguments: {flags}')
    return args


def main():
    args = command_args()
    output_ready(args.out)
    if args.mode == 'sample':
        return sample_until_stopped(Path(args.out))
    if args.mode == 'merge':
        return merged_streams([(path, None) for path in args.streams], args.out)

    packages = package_list()
    jail = jail_tests(packages) if args.mode == 'run' and args.jail else None
    if jail is not None:
        packages = [package for package in packages if package in jail]
    history = history_tests(args.history)
    counts = shard_counts(packages)
    selected = [package for package in packages if counts[package] > 1]
    raw_dir = Path(args.out).parent / 'unit-shards'
    if args.mode == 'run':
        raw_dir.mkdir(exist_ok=True)
        for suffix in ('*.json', '*.err'):
            for old in raw_dir.glob(suffix):
                old.unlink()

    with tempfile.TemporaryDirectory(prefix='test-shard-') as binary_dir:
        return run_packages(args, packages, selected, counts, history, raw_dir, Path(binary_dir), jail)


def run_packages(args, packages, selected, counts, history, raw_dir, binary_dir, jail):
    processes = []
    streams = []
    exits = []
    expected = {}
    run_env = os.environ.copy()
    run_env.pop('PFM_TEST_PFM_BINARY', None)
    run_env.pop('PFM_TEST_MOCK_ENGINE_BINARY', None)
    prebuild_errors = []
    if args.mode == 'run':
        build_env = os.environ.copy()
        # As testjail.GoBuild builds them: the test binaries' own compile flags and no -trimpath, which keys
        # every package apart, so these builds link what the tests' compile left in the cache.
        gcflags = PFM_GCFLAGS.search(os.environ.get('GOFLAGS', ''))
        build_env.update({'CGO_ENABLED': '0', 'GOFLAGS': gcflags.group() if gcflags else '', 'GOTOOLCHAIN': 'local',
                          'GOTELEMETRY': 'off', 'HOME': os.environ.get('HOME', '')})
        # Both builds run at once and both finish before any test process starts.
        builds = []
        for name, variable in (('pfm', 'PFM_TEST_PFM_BINARY'),
                               ('mock-engine', 'PFM_TEST_MOCK_ENGINE_BINARY')):
            prebuilt = binary_dir / name
            target = './cmd/' + name
            proc = subprocess.Popen(['go', 'build', '-buildvcs=false', '-o', str(prebuilt), target],
                                    cwd=MODULE, env=build_env, text=True, stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT)
            builds.append((name, variable, prebuilt, target, proc))
        for name, variable, prebuilt, target, proc in builds:
            built, _ = proc.communicate()
            if proc.returncode:
                output = built or f'go build exited {proc.returncode}'
                prebuild_errors.append((target, output))
                print(f'test-shard: prebuilt {name} build failed: {output.rstrip()}', file=sys.stderr)
            else:
                run_env[variable] = str(prebuilt)

    load = LoadRecord(Path(args.out).with_suffix('.load'))
    if args.mode == 'run':
        load.start()

    def start(command, cwd, package=None):
        index = len(streams) + 1
        path = raw_dir / f'{index}.json'
        stdout = open(path, 'wb')
        stderr = open(path.with_suffix('.err'), 'wb')
        try:
            proc = subprocess.Popen(command, cwd=cwd, env=run_env, stdout=stdout, stderr=stderr)
        except OSError as exc:
            stdout.close()
            stderr.close()
            for running, _, _, _ in processes:
                running.kill()
                running.wait()
            error(f'could not run package {package or command[-1]}: {exc}')
        stdout.close()
        stderr.close()
        processes.append((proc, path, package, command[0]))
        streams.append((path, package))
        return proc

    def finish(procs):
        for proc, path, _, executable in procs:
            proc.wait()
            stderr = path.with_suffix('.err').read_bytes()
            if stderr:
                sys.stderr.buffer.write(stderr)
            if proc.returncode:
                exits.append((path, proc.returncode, executable))

    # The packages that ran longest in the history start first: the stream ends with the last of them.
    unsharded = longest_first([package for package in packages if package not in selected], package_elapsed(args.history))
    if args.mode == 'run' and unsharded:
        only_jail = ['-exec', write_jail_exec(binary_dir, {package: jail[package] for package in unsharded})] if jail else []
        # The default timeout goes first so a caller's -timeout wins.
        start(['go', 'test', '-timeout', os.environ['PFM_FENCE_TEST_TIMEOUT'], *only_jail, *args.flags, '-count=' + os.environ['PFM_FENCE_TEST_COUNT'], '-json', *unsharded], MODULE)

    for package in selected:
        binary = binary_dir / (package.rsplit('/', 1)[-1] + '.test')
        build_flags = args.build_flags if args.mode == 'run' else []
        compile_run = subprocess.run(['go', 'test', '-c', '-o', str(binary), *build_flags, package], cwd=MODULE,
                                     env=run_env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if compile_run.returncode:
            if compile_run.stdout:
                sys.stderr.write(compile_run.stdout)
            if args.mode == 'plan':
                error(f'compiling package {package} failed', 1)
            path = raw_dir / f'{len(streams) + 1}.json'
            with open(path, 'w', encoding='utf-8') as output:
                for line in compile_run.stdout.splitlines(keepends=True):
                    output.write(json.dumps({'Action': 'output', 'Package': package, 'Output': line}) + '\n')
                output.write(json.dumps({'Action': 'fail', 'Package': package, 'Elapsed': 0}) + '\n')
            streams.append((path, package))
            break
        try:
            names = jail[package] if jail else list_tests(package, str(binary), run_env)
        except SystemExit:
            for proc, _, _, _ in processes:
                proc.kill()
                proc.wait()
            raise
        shards, costs = assignments(names, counts[package], (history or {}).get(package, {}))
        if args.mode == 'plan':
            for index, shard in enumerate(shards, 1):
                print(f'{package}\t{index}\t{",".join(shard)}\t{costs[index - 1]:.3f}')
            continue
        expected[package] = [name for shard in shards for name in shard]
        group = []
        for shard in shards:
            command = ['go', 'tool', 'test2json', '-t', '-p', package, str(binary), '-test.v=test2json',
                       '-test.count=' + os.environ['PFM_FENCE_TEST_COUNT'], '-test.timeout', os.environ['PFM_FENCE_TEST_TIMEOUT'], '-test.run', exactly(shard), *args.binary_flags]
            start(command, package_dir(package), package)
            group.append(processes[-1])
        finish(group)

    if args.mode == 'plan':
        return 0
    if processes and processes[0][2] is None:
        finish(processes[:1])
    load.finish()
    code = merged_streams(streams, args.out, expected, {package: jail[package] for package in unsharded} if jail else None)
    if prebuild_errors:
        with open(args.out, 'ab') as output:
            for target, build_error in prebuild_errors:
                for line in build_error.splitlines(keepends=True):
                    output.write(json.dumps({'Action': 'build-output', 'ImportPath': target,
                                             'Output': line if line.endswith('\n') else line + '\n'}).encode() + b'\n')
                output.write(json.dumps({'Action': 'build-fail', 'ImportPath': target}).encode() + b'\n')
    for path, returncode, executable in exits:
        if code == 0 or returncode != 1:
            print(f'test-shard: {executable} for {path} exited {returncode}', file=sys.stderr)
    return 1 if exits or prebuild_errors else code


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except OSError as exc:
        error(str(exc))
PY
