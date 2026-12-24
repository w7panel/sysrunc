#!/bin/sh
set -eu

marker="$1"
image=registry.cdn.w7.cc/library/busybox:1.36
network="mh-host-${marker}"
container="mh-host-web-${marker}"

cleanup() {
  docker rm -f "$container" >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker network create "$network"
docker run -d --name "$container" --network "$network" \
  -p 127.0.0.1:18080:8080 "$image" sh -ec \
  "mkdir -p /www; echo ${marker} > /www/index.html; exec httpd -f -p 8080 -h /www"

attempt=0
until docker run --rm --network "$network" "$image" wget -qO- "http://${container}:8080/"; do
  attempt=$((attempt + 1))
  [ "$attempt" -lt 15 ] || exit 1
  sleep 1
done

wget -qO- http://127.0.0.1:18080/
