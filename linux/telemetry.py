"""One-second samples for the PC Control detail view.

Each metric becomes one SmartThings row: twelve 10-second buckets (2 minutes)
drawn with block glyphs, then the latest reading. Buckets with no samples are
drawn as a fullwidth dot, which is as wide as a block on the phone, so every
row shares the same time axis. History is kept on disk so a service restart or
deploy does not wipe the graph.
"""
from collections import deque
from pathlib import Path
import json
import math
import os
import subprocess
import time

LEVELS = '▁▂▃▄▅▆▇█'
MISSING = '・'
SAMPLE_SECONDS = 1
BUCKETS, BUCKET_SECONDS = 12, 10
WINDOW = BUCKETS * BUCKET_SECONDS
# Row order. Units live in the SmartThings row titles ("GPU 사용률 (%)" ...): the row
# draws the value in the same large font as the graph, so the value is written in
# superscript digits to keep it small, and superscript has no clean % or °C.
UNITS = {'cpu': '', 'ram': '', 'gpu': '', 'vram': '', 'cpuTemp': '', 'gpuTemp': '', 'power': '', 'cpuPower': ''}
SEPARATOR = ' │ '
SUPERSCRIPT = str.maketrans('0123456789.-', '⁰¹²³⁴⁵⁶⁷⁸⁹·⁻')
# Graph floor per metric; temperatures start at 25 °C so idle-to-load changes are visible.
FLOORS = {'gpuTemp': 25, 'cpuTemp': 25}
# A displayed value only changes when the reading moves this far, so idle jitter
# does not turn into a SmartThings event every poll.
STEPS = {'gpu': 2, 'cpu': 2, 'gpuTemp': 1, 'cpuTemp': 1, 'power': 3, 'cpuPower': 1, 'vram': 0.1, 'ram': 0.1}
SAVE_SECONDS = 60
STATE = Path.home() / '.local/state/smartthings-pc-control/trends.json'
CPU_PACKAGE = Path('/sys/class/powercap/intel-rapl:0')


def counters():
    values = list(map(int, Path('/proc/stat').read_text().splitlines()[0].split()[1:9]))
    return sum(values), values[3] + values[4]


def cpu_energy(zone=CPU_PACKAGE):
    """Read the CPU package counter in microjoules with its rollover range."""
    try:
        energy = int((zone / 'energy_uj').read_text())
        maximum = int((zone / 'max_energy_range_uj').read_text())
    except (OSError, ValueError):
        return None
    if 0 <= energy < maximum:
        return time.monotonic(), energy, maximum
    return None


def cpu_watts(previous, current):
    if previous is None or current is None:
        return None
    before, old_energy, old_range = previous
    after, energy, maximum = current
    if after <= before or maximum != old_range:
        return None
    return ((energy - old_energy) % maximum) / 1_000_000 / (after - before)


def sample(previous, current):
    total, idle = current
    old_total, old_idle = previous
    values, limits = {}, {'cpu': 100, 'gpu': 100, 'cpuTemp': 100, 'gpuTemp': 100}
    if total > old_total:
        values['cpu'] = 100 * (1 - (idle-old_idle)/(total-old_total))
    mem = {line.split(':')[0]: int(line.split()[1]) / 2**20
           for line in Path('/proc/meminfo').read_text().splitlines()
           if line.startswith(('MemTotal:', 'MemAvailable:'))}
    limits['ram'] = mem['MemTotal']
    values['ram'] = mem['MemTotal'] - mem['MemAvailable']
    for sensor in Path('/sys/class/hwmon').glob('hwmon*'):
        if (sensor/'name').read_text().strip() == 'k10temp':
            values['cpuTemp'] = int((sensor/'temp1_input').read_text())/1000
            break
    query = 'utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw,power.limit'
    try:
        row = subprocess.check_output(['nvidia-smi', '-i', '0', '--query-gpu='+query,
                                      '--format=csv,noheader,nounits'], text=True, timeout=4)
        for name, field in zip(('gpu', 'gpuTemp', 'vram', 'vramTotal', 'power', 'powerLimit'), row.split(',')):
            try:
                number = float(field.strip())
            except ValueError:
                continue
            if math.isfinite(number):
                if name == 'vramTotal':
                    limits['vram'] = number / 1024
                elif name == 'powerLimit':
                    limits['power'] = number
                else:
                    values[name] = number / 1024 if name == 'vram' else number
    except (OSError, subprocess.SubprocessError):
        pass
    return values, limits


def steady(key, value, shown):
    """Keep the previously shown value while the reading stays within its step."""
    if value is None:
        return None
    if shown is not None and abs(value - shown) < STEPS[key]:
        return shown
    return value


def render(history, now, limits, shown):
    lines = {}
    for key, unit in UNITS.items():
        buckets = [[] for _ in range(BUCKETS)]
        for when, row in history:
            age = int((now-when)//BUCKET_SECONDS)
            if 0 <= age < BUCKETS and key in row:
                buckets[BUCKETS-1-age].append(row[key])
        observed = [max(b) for b in buckets if b]
        floor = FLOORS.get(key, 0)
        ceiling = limits.get(key) or max([1, *observed])
        span = max(1e-9, ceiling - floor)
        graph = ''.join(
            LEVELS[min(7, max(0, round((max(b)-floor)*7/span)))] if b else MISSING
            for b in buckets)
        last = history[-1][1].get(key) if history and now - history[-1][0] < 3*SAMPLE_SECONDS else None
        shown[key] = steady(key, last, shown.get(key))
        precision = 1 if key in ('vram', 'ram') else 0
        value = '—' if shown[key] is None else f'{shown[key]:.{precision}f}'.translate(SUPERSCRIPT) + unit
        lines[key] = f'{graph}{SEPARATOR}{value}'
    return lines


def load(now):
    try:
        saved = json.loads(STATE.read_text())
        return [(when, row) for when, row in saved['history']
                if now - WINDOW <= when <= now and isinstance(row, dict)], saved.get('limits', {})
    except (OSError, ValueError, KeyError, TypeError):
        return [], {}


def save(history, limits):
    STATE.parent.mkdir(parents=True, exist_ok=True)
    temp = STATE.with_suffix('.tmp')
    rows = [(round(when, 1), {k: round(v, 2) for k, v in row.items()}) for when, row in history]
    temp.write_text(json.dumps({'history': rows, 'limits': limits}, separators=(',', ':')))
    os.replace(temp, STATE)


def collect(controller):
    # Wall-clock timestamps so the saved history lines up after a restart.
    history = deque(load(time.time())[0], maxlen=WINDOW // SAMPLE_SECONDS + 1)
    limits = load(time.time())[1]
    shown = {}
    previous, previous_energy, saved_at = None, None, time.monotonic()
    if history:
        controller.trends = render(history, time.time(), limits, shown)
    while not controller.stop.is_set():
        start = time.monotonic()
        now = time.time()
        energy = cpu_energy()
        watts = cpu_watts(previous_energy, energy)
        previous_energy = energy
        try:
            current = counters()
            if previous is not None:
                values, fresh = sample(previous, current)
                if watts is not None:
                    values['cpuPower'] = watts
                limits.update(fresh)
                history.append((now, values))
                controller.trends = render(history, now, limits, shown)
                if start - saved_at >= SAVE_SECONDS:
                    save(history, limits)
                    saved_at = start
            previous = current
        except (OSError, ValueError, IndexError):
            previous = None
        interval = 1 if previous is not None and len(history) == 0 else SAMPLE_SECONDS
        controller.stop.wait(max(0, interval - (time.monotonic()-start)))
    if history:
        save(history, limits)
