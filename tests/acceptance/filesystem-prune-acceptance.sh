#!/usr/bin/env bash
set -euo pipefail
image=${1:?usage: bash tests/acceptance/filesystem-prune-acceptance.sh IMAGE EVIDENCE_DIR}
evidence=${2:?evidence directory required}
work=$(mktemp -d "${RUNNER_TEMP:-/tmp}/simplenvr-prune.XXXXXX")
state=$work/state
bin=$work/bin
fixture=$work/fixture
disk=$work/volume.img
name=simplenvr-prune-$$
mkdir -p "$evidence" "$state" "$bin" "$fixture"
chmod 755 "$work" "$bin" "$fixture"
cleanup() {
  docker logs "$name" > "$evidence/runtime-container.log" 2>&1 || true
  docker rm -f "$name" >/dev/null 2>&1 || true
  sudo chattr -R -i "$state" >/dev/null 2>&1 || true
  sudo umount "$state" >/dev/null 2>&1 || true
  sudo rm -rf -- "$work"
}
trap cleanup EXIT

# A real, small ext4 volume: fstatfs reports a real used percentage and available bytes.
truncate -s 64M "$disk"
sudo mkfs.ext4 -q -F -m 0 -O '^has_journal' "$disk"
sudo mount -o loop "$disk" "$state"
sudo chown "$(id -u):$(id -g)" "$state"
python3 - "$state" <<'PY'
import json,os,sys
root=sys.argv[1]
MIB=1024*1024
def put(path,size=0,text=None):
    os.makedirs(os.path.dirname(path),exist_ok=True)
    with open(path,'wb') as f:
        f.write(text.encode() if text is not None else b'\0'*size)
days=['20200101','20200102','20200103','20200104','20200105']
for cam in ('id_a','id_b'):
    base=os.path.join(root,cam)
    for day in days:
        for n in (1,2,3):
            put(f'{base}/{day}/seg{n}.mp4',MIB)
    put(f'{base}/20991231/floor.mp4',MIB)
    put(f'{base}/20190101/leftover.tmp',text='leftover evidence\n')
    put(f'{base}/loose.mp4',text='loose published-looking file\n')
put(root+'/id_a/temp/retained-evidence/event.mp4',text='synthetic retained event input\n')
put(root+'/id_a/temp/retained-evidence/recovery.json',text='synthetic checkpoint evidence, not a valid recovery authorization\n')
put(root+'/id_a/buffer/retained-unreported.mp4',text='synthetic unreported prebuffer evidence\n')
put(root+'/id_a/buffer/retained-big.mp4',8*MIB)
os.makedirs(root+'/id_live',exist_ok=True)
cameras={}
for ident,name,recording,mode in [('id_a','Alpha',False,'no_recording'),('id_b','Bravo',False,'no_recording'),('id_live','Live',True,'continuous')]:
    cameras[ident]={'id':ident,'name':name,'rtsp_url':'rtsp://synthetic-fixture/'+ident,'record_dir':'/recordings/'+ident,'is_recording':recording,'retention_days':7,'recording_mode':mode}
events=[]
for name in ('Alpha','Bravo'):
    for day in days:
        stamp=f'{day[:4]}-{day[4:6]}-{day[6:]}T10:00:00Z'
        events.append({'id':name+'-'+day,'camera_name':name,'label':'fixture','start_time':stamp,'duration_seconds':5,'created_at':stamp})
events.append({'id':'Live-20200101','camera_name':'Live','label':'fixture','start_time':'2020-01-01T10:00:00Z','duration_seconds':5,'created_at':'2020-01-01T10:00:00Z'})
with open(root+'/cameras.json','w') as f:
    json.dump({'cameras':cameras,'camera_order':list(cameras),'events':events},f)
PY

docker run --rm --network none --entrypoint /usr/bin/ffmpeg \
  --mount "type=bind,src=$fixture,dst=/fixture" "$image" \
  -nostdin -v error -f lavfi -i testsrc2=size=256x144:rate=10 \
  -t 2 -c:v mpeg4 -threads 1 -an -y /fixture/source.mp4
# Substitute only the capture input. This is real FFmpeg in the runtime image,
# but it is deliberately NOT live RTSP acceptance.
cat > "$bin/ffmpeg" <<'SH'
#!/bin/sh
segment=0
last=
for arg do
  test "$arg" != '-segment_list' || segment=1
  last=$arg
done
if test "$segment" -eq 1; then
  exec /usr/bin/ffmpeg -nostdin -v error -re -stream_loop -1 -i /fixture/source.mp4 -map 0:v:0 -c copy -f segment -segment_time 5 -segment_format mp4 -reset_timestamps 1 -strftime 1 -segment_list pipe:1 -segment_list_type csv -segment_list_size 0 "$last"
fi
exec /usr/bin/ffmpeg -nostdin -v error -re -stream_loop -1 -i /fixture/source.mp4 -t 600 -c copy -f mp4 -movflags faststart -y "$last"
SH
chmod 755 "$bin/ffmpeg"
SIMPLENVR_E2E_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
export SIMPLENVR_E2E_PASSWORD
printf '%s\n' "$SIMPLENVR_E2E_PASSWORD" | docker run --rm -i \
  --mount "type=bind,src=$state,dst=/recordings" "$image" auth set-password ci-prune
sudo chown -R 0:0 "$state"
sudo chmod 700 "$state"
docker run -d --name "$name" --read-only --cap-drop ALL --cap-add NET_BIND_SERVICE \
  --security-opt no-new-privileges --tmpfs /certs:rw,nosuid,nodev,noexec \
  --tmpfs /tmp:rw,nosuid,nodev,noexec,size=64m \
  -p 127.0.0.1::443 \
  --env PATH=/fixture-bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
  --mount "type=bind,src=$state,dst=/recordings" \
  --mount "type=bind,src=$fixture,dst=/fixture,readonly" \
  --mount "type=bind,src=$bin,dst=/fixture-bin,readonly" "$image" >/dev/null
image_id=$(docker image inspect -f '{{.Id}}' "$image")

wait_ready() {
  for attempt in $(seq 1 60); do
    if docker exec "$name" wget --no-check-certificate -q -O /dev/null https://127.0.0.1/auth/login; then return 0; fi
    sleep 0.5
  done
  docker logs "$name"
  return 1
}
drive() {
  local phase=$1 port ifindex
  port=$(docker inspect -f '{{(index (index .NetworkSettings.Ports "443/tcp") 0).HostPort}}' "$name")
  ifindex=$(docker exec "$name" cat /sys/class/net/eth0/iflink)
  [[ "$ifindex" =~ ^[1-9][0-9]*$ ]]
  timeout --kill-after=10 400 python3 tests/acceptance/browser_network_ready.py \
    --ifindex "$ifindex" --evidence "$evidence" -- \
    python3 tests/acceptance/filesystem_prune_acceptance.py --phase "$phase" \
    --origin "https://127.0.0.1:$port" --container "$name" --state "$state" \
    --evidence "$evidence" --commit "${GITHUB_SHA:-$(git rev-parse HEAD)}" --image-id "$image_id"
}

wait_ready
drive main
docker stop --timeout 75 "$name" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$name")" -eq 0
docker logs "$name" 2>&1 | grep -F 'Shutdown complete; recording intent persisted'
sudo python3 - "$state/cameras.json" <<'PY'
import json,os,stat,sys
p=sys.argv[1]
mode=stat.S_IMODE(os.stat(p).st_mode)
assert mode==0o600, oct(mode)
with open(p) as f: d=json.load(f)
assert d['max_filesystem_used_percent']==10, d.get('max_filesystem_used_percent')
assert d['cameras']['id_live']['is_recording'] is True
assert all(c['retention_days']==0 for c in d['cameras'].values()), d['cameras']
PY
docker start "$name" >/dev/null
wait_ready
drive restart
docker stop --timeout 75 "$name" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$name")" -eq 0
printf 'FILESYSTEM_PRUNE_VERIFIED image_id=%s filesystem=ext4_loop restart=checked live_rtsp=not_tested zfs=not_tested age_cleanup_tick=not_tested\n' "$image_id"
