#!/usr/bin/env bash
# Measure monitor-to-monitor latency. Policy-only WirePlumber has no hardware
# monitors. The private PipeWire server and all data live in a temporary tree.
set -euo pipefail
cd "$(dirname "$0")"
seconds=${1:-30}
eq=${2:-}
if [[ $# -gt 2 || ( -n $eq && $eq != --eq ) || ! $seconds =~ ^[1-9][0-9]*$ ]] || (( seconds < 3 || seconds > 3600 )); then
    echo 'Usage: scripts/spatial-bench.sh [3..3600 seconds] [--eq]' >&2
    exit 2
fi
for tool in timeout pipewire wireplumber dbus-run-session pw-cli pw-record pw-play pw-top pw-link python3; do
    command -v "$tool" >/dev/null
done
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export XDG_RUNTIME_DIR="$work" XDG_DATA_HOME="$work/data" XDG_STATE_HOME="$work/state"
export XDG_CONFIG_HOME="$work/config" XDG_CACHE_HOME="$work/cache"
export PIPEWIRE_RUNTIME_DIR="$work" PIPEWIRE_REMOTE=pipewire-0 GIO_USE_VFS=local
unset PIPEWIRE_CONFIG_DIR PIPEWIRE_CONFIG_NAME
python3 build-hrir-bank.py --out "$work/bank" ${AURICLE_SOFA:+--sofa "$AURICLE_SOFA"}
python3 build-graph.py --bank "$work/bank" --out "$work/bench.conf" --target private_null ${eq:+"$eq"}

dbus-run-session -- bash -seu -- "$seconds" "$eq" <<'INNER'
set -o pipefail
cd "$PIPEWIRE_RUNTIME_DIR"
seconds=$1
eq=$2
pids=()
cleanup() {
    # Disconnect clients before the private server to avoid a broken pipe.
    for ((i=${#pids[@]}-1; i>=0; i--)); do
        if kill "${pids[i]}" 2>/dev/null; then
            wait "${pids[i]}" || true
        fi
    done
}
trap cleanup EXIT
wait_for() {
    for _ in {1..100}; do
        if "$@" >/dev/null 2>&1; then return; fi
        sleep 0.05
    done
    echo "Timed out waiting for $*" >&2
    exit 1
}
pipewire &
pids+=($!)
wait_for test -S "$PWD/pipewire-0"
wireplumber -p policy &
pids+=($!)
pw-cli create-node adapter '{factory.name=support.null-audio-sink node.name=private_null media.class=Audio/Sink audio.position=[FL FR] object.linger=true}'
port_ready() { pw-link -io | grep -Fx "$1"; }
wait_for port_ready private_null:monitor_FL
pipewire -c "$PWD/bench.conf" &
pids+=($!)
wait_for port_ready auricle_spatial:monitor_FL
if [[ $eq == --eq ]]; then
    # Only one graph exists on this private server. Identify it by Props,
    # since the node exposing the controls differs by PipeWire version.
    found=0
    for node in $(pw-cli ls Node | awk '/id [0-9]+,/{print int($2)}'); do
        if pw-cli enum-params "$node" Props | grep -F 'eqL0:Gain' >/dev/null; then
            pw-cli set-param "$node" Props '{ params = [
                "eqL0:Gain" -4.0 "eqL1:Gain" 6.0 "eqL2:Gain" -2.0
                "eqR0:Gain" -4.0 "eqR1:Gain" 6.0 "eqR2:Gain" -2.0
            ] }' >/dev/null
            found=1
            break
        fi
    done
    [[ $found == 1 ]]
fi
timeout --signal=INT "$((seconds+20))" pw-record --target 0 --raw --channels 4 --rate 48000 --format f32 --latency 128 - >rec.f32 &
record=$!
pids+=("$record")
wait_for port_ready pw-record:input_RR
pw-link auricle_spatial:monitor_FL pw-record:input_FL
pw-link auricle_spatial:monitor_FR pw-record:input_FR
pw-link private_null:monitor_FL pw-record:input_RL
pw-link private_null:monitor_FR pw-record:input_RR
pw-link -l | grep -F 'private_null:playback_FL'
pw-top -b -n "$seconds" >top.log &
top=$!
pids+=("$top")
python3 - "$seconds" <<'PY' | timeout "$((seconds+15))" pw-play --target auricle_spatial --raw --channels 2 --format s16 --rate 48000 --latency 128 -
import sys
import struct

for i in range(int(sys.argv[1])*4):
    pcm = bytearray(12000*4)
    struct.pack_into("<h",pcm,6000*4+2*(i%2),8192)
    sys.stdout.buffer.write(pcm)
PY
wait "$top"
# Under scheduler pressure playback may take longer than the PCM duration.
# Trigger timeout only after drain and a final tail of captured silence.
sleep 0.25
kill -ALRM "$record"
# The recorder is an indefinite stream. Only the scheduled timeout may end it.
status=0
wait "$record" || status=$?
if [[ $status != 124 ]]; then
    echo "Unexpected recorder exit status $status" >&2
    exit 1
fi
python3 - "$seconds" "$eq" <<'PY'
import array
import math
import sys

# One four-channel capture clock for input L/R and output L/R. Inspect
# bounded blocks so a longer run never has to fit in process memory.
import cmath
import wave
import struct

def gain(samples, freq):
    return abs(sum(v*cmath.exp(-2j*math.pi*freq*i/48000) for i,v in enumerate(samples)))

def check_eq(side, ear, samples, amplitude):
    # Compare the processed impulse to its own unequalized SOFA reference.
    angle = "030" if side == 0 else "330"
    with wave.open(f"bank/{angle}.wav", "rb") as w:
        impulse = struct.unpack(f"<{w.getnframes()*2}h", w.readframes(w.getnframes()))[ear::2]
    ratios = []
    for freq, target in ((100, -4), (1000, 6), (8000, -2)):
        db = 20*math.log10(gain(samples, freq)/gain(impulse, freq)*32768/amplitude)
        ratios.append(round(db, 2))
        if abs(db-target) > 0.35:
            sys.exit(f"unexpected {freq} Hz gain: {db:.2f} dB")
    print("EQ gain dB, input/output", side, ear, ratios)

checked = set()
lags = [[], []]
with open("rec.f32", "rb") as stream:
    tail = b""
    while block := stream.read(48000*16):
        buf = tail + block
        data = array.array("f", buf)
        for side in (0, 1):
            for i, v in enumerate(data[side::4][:-1024]):
                if abs(v) < 0.1:
                    continue
                for ear in (0, 1):
                    samples = data[4*i+2+ear:4*(i+1024):4]
                    peak = max(range(len(samples)), key=lambda k: abs(samples[k]))
                    if abs(samples[peak]) < 1e-5:
                        sys.exit("silent output")
                    lags[side != ear].append(peak)
                    if sys.argv[2] and (side, ear) not in checked:
                        check_eq(side, ear, samples, v)
                        checked.add((side, ear))
        tail = buf[-1024*16:]

def describe(name, values):
    values.sort()
    if not values:
        sys.exit("no " + name + " samples")
    pct = [values[math.ceil(p*len(values))-1] for p in (.50, .95, .99)]
    print(f"{name} n={len(values)} p50/p95/p99", *pct)
    return pct

if sys.argv[2] and len(checked) != 4:
    sys.exit("missing EQ channel measurements")
near = describe("Near peak, samples", lags[0])
far = describe("Far peak, samples", lags[1])
busy = []
errors = []
with open("top.log") as log:
    for line in log:
        fields = line.split()
        if not fields or fields[0]!="R" or fields[-1] not in ("auricle_spatial","auricle_spatial_out"):
            continue
        errors.append(int(fields[8]))
        if fields[-1]=="auricle_spatial_out":
            for unit,mul in [("us",1),("ms",1000),("ns",0.001)]:
                if fields[5].endswith(unit):
                    busy.append(round(float(fields[5][:-2])*mul,2))
describe("Output busy, microseconds (pw-top snapshots)", busy)
print("Maximum PipeWire ERR counter",max(errors))
print("Recorded impulses",len(lags[0]),"of",4*int(sys.argv[1]))
print(f"Near p99 {near[2]/48:.3f} ms, far p99 {far[2]/48:.3f} ms at 48 kHz")
if len(lags[0])!=4*int(sys.argv[1]) or near[0]>=far[0] or far[2]>=480 or max(errors)>0:
    sys.exit("missing impulses, reversed channels, latency budget or PipeWire errors")
PY
INNER
