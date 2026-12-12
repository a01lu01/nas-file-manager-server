#!/bin/sh
# Exercise only a local test image and a disposable, private work directory.
set -eu
image=${1:-nfm-media-worker:local}
test "$(id -u)" != 0 || { echo 'Run as a non-root Docker user' >&2; exit 2; }
umask 077
base=$(mktemp -d "${TMPDIR:-/tmp}/nfm-worker-probe.XXXXXXXX")
trap 'rm -rf -- "$base"' EXIT
mkdir -p "$base/work/jobs"
# The test has no network and no real credentials.
printf '%s\n' 'offline-container-check-placeholder-only' > "$base/key"
run_image() {
  docker run --pull=never --rm --network=none --user "$(id -u):$(id -g)" \
    --read-only --cap-drop ALL --security-opt no-new-privileges \
    --pids-limit 128 --cpus 1.5 --memory 1g \
    --mount "type=bind,src=$base/key,dst=/run/secrets/nfm-node,readonly" "$@"
}
mounted() {
  run_image --mount "type=bind,src=$base/work,dst=/work" "$@"
}
doctor() {
  mounted "$image" doctor -config /etc/nfm-media/config.json
}
if run_image "$image" doctor -config /etc/nfm-media/config.json >"$base/missing" 2>&1; then exit 1; fi
grep -q 'work_mount_missing' "$base/missing"
chmod 0644 "$base/key"
if doctor >"$base/wrong" 2>&1; then exit 1; fi
grep -q 'node_key_permissions' "$base/wrong"
chmod 0600 "$base/key"
doctor > "$base/ready"
grep -q '"decode_threads":1' "$base/ready"
grep -q '"milliCpu":1500' "$base/ready"
grep -q '"memoryBytes":1073741824' "$base/ready"
cat "$base/ready"
mounted --entrypoint /bin/sh "$image" -ec '
  cat /usr/share/nfm-media/packages /usr/share/nfm-media/tool-versions
  test -s /usr/share/nfm-media/ffmpeg-license
  test -s /usr/share/doc/util-linux/copyright
  test -s /usr/share/doc/ffmpeg/copyright
  ffmpeg -v error -nostdin -n -filter_threads 1 \
    -f lavfi -i testsrc2=size=480x270:rate=30 -f lavfi -i sine=frequency=440:sample_rate=48000 \
    -t 3 -c:v libx264 -preset ultrafast -crf 12 -threads:v 1 -c:a aac /work/clip.mov
'
mounted "$image" encode-local -config /etc/nfm-media/config.json \
  -source /work/clip.mov -profile course-avc > "$base/result"
grep -q 'trial_ready_for_review' "$base/result"
doctor > "$base/again"
grep -q '"status":"ready"' "$base/again"
echo 'PASS: mount, key isolation, limits, tool manifest, local encode, restart'
