#!/usr/bin/env python3
"""Measure one synthetic encode/decode workload on the confirmed dual-NUMA host."""
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time


NODE0 = '0-17,40-57'
NODE1 = '20-37,60-77'
CROSS = '0-17,20-37,40-57,60-77'
FFMPEG = '/usr/bin/ffmpeg'


def ffmpeg(work, cpus, args):
    environment = {**os.environ, 'TMPDIR': str(work)}
    command = ['/usr/bin/taskset', '-c', cpus, FFMPEG, '-hide_banner',
               '-nostdin', '-loglevel', 'error', '-n'] + args
    start = time.monotonic()
    subprocess.run(command, cwd=work, env=environment, check=True, timeout=180)
    return time.monotonic() - start


def sha256(file):
    with file.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def job(work, name, cpus, threads):
    output = work / (name + '.mp4')
    encode = ffmpeg(work, cpus, ['-hwaccel', 'none', '-threads', str(threads), '-i', 'source.mov',
                                '-map', '0:v:0', '-map', '0:a:0', '-c:v', 'libx264', '-preset', 'fast',
                                '-crf', '24', '-threads:v', str(threads), '-pix_fmt', 'yuv420p',
                                '-c:a', 'copy', '-movflags', '+faststart', output.name])
    decode = ffmpeg(work, cpus, ['-xerror', '-err_detect', 'explode', '-hwaccel', 'none',
                                '-threads', str(threads), '-i', output.name, '-map', '0:v',
                                '-map', '0:a', '-f', 'null', '-'])
    started = time.monotonic()
    digest = sha256(output)
    return {'name': name, 'cpus': cpus, 'threads': threads, 'encode_seconds': round(encode, 3),
            'decode_seconds': round(decode, 3), 'digest_seconds': round(time.monotonic() - started, 3),
            'bytes': output.stat().st_size, 'sha256': digest}


def run(work):
    assert work.parent == Path('/data/nfm-media-worker'), 'expected private HDD parent'
    assert os.path.ismount('/data') and work.parent.stat().st_dev == Path('/data').stat().st_dev
    assert shutil.disk_usage(work.parent).free >= 2 * 1024 ** 3
    physical = set(range(80))
    assert physical <= os.sched_getaffinity(0)
    work.mkdir(mode=0o700)
    duration = 18
    generated = ffmpeg(work, NODE0, ['-f', 'lavfi', '-i', 'testsrc2=size=1920x1080:rate=30',
                                    '-f', 'lavfi', '-i', 'sine=frequency=1000:sample_rate=48000',
                                    '-t', str(duration), '-c:v', 'libx264', '-preset', 'ultrafast',
                                    '-crf', '18', '-threads:v', '18', '-pix_fmt', 'yuv420p',
                                    '-c:a', 'aac', '-b:a', '160k', 'source.mov'])
    runs = []
    for name, cpus, threads in [('same-node', NODE0, 18), ('cross-node', CROSS, 36)]:
        start = time.monotonic()
        sample = job(work, name, cpus, threads)
        runs.append({'mode': name, 'elapsed_seconds': round(time.monotonic() - start, 3), 'jobs': [sample]})
    start = time.monotonic()
    with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
        jobs = [pool.submit(job, work, 'dual-node-a', NODE0, 18),
                pool.submit(job, work, 'dual-node-b', NODE1, 18)]
        samples = [future.result() for future in jobs]
    runs.append({'mode': 'dual-node', 'elapsed_seconds': round(time.monotonic() - start, 3), 'jobs': samples})
    source = work / 'source.mov'
    result = {'source_bytes': source.stat().st_size, 'source_sha256': sha256(source),
              'source_seconds': duration, 'source_generation_seconds': round(generated, 3),
              'settings': '1080p30, h264, preset fast, CRF 24, AAC original track', 'runs': runs}
    payload = json.dumps(result, indent=2) + '\n'
    (work / 'baseline.json').write_text(payload, encoding='utf-8')
    print(payload, end='')


if __name__ == '__main__':
    os.umask(0o077)
    run(Path(sys.argv[1]).resolve(strict=False))
