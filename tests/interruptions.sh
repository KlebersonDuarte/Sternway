#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

readonly victim=sternway-victim
readonly node=sternway-control-plane
log=$(mktemp)

platform() { docker compose run --rm -T platform "$@"; }

commits() {
  platform kubectl -n gitea exec gitea-0 -- \
    git -C /var/lib/gitea/git/repositories/operator/platform.git rev-list --count main | tail -n 1
}

up() {
  local start=$SECONDS
  platform up >"$log" 2>&1 || { cat "$log"; exit 1; }
  printf 'ok  %-55s %4s s\n' "$1" $((SECONDS - start))
}

kill_up_when() {
  local reached=$1 delay=$2 client
  docker compose run --rm -T --name "$victim" platform up >"$log" 2>&1 &
  client=$!
  until "$reached"; do
    kill -0 "$client" 2>/dev/null || { cat "$log"; echo "error: up ended before it was interrupted"; exit 1; }
    sleep 0.5
  done
  sleep "$delay"
  docker kill "$victim" >/dev/null
  wait "$client" || true
}

node_exists() { docker inspect "$node" >/dev/null 2>&1; }
install_started() { grep -q 'helm_release.gitea: Creating' "$log"; }

platform down >/dev/null

kill_up_when node_exists 5
up "Recovers from a stop while creating the cluster"

platform down >/dev/null
kill_up_when install_started 5
up "Recovers from a stop while installing"

before=$(commits)
platform stop
up "Turns on again after being turned off"
after=$(commits)
[ "$after" = "$before" ] || { echo "error: the Git history had $before commits and has $after"; exit 1; }
echo "ok  The Git history was kept: $before commits"

docker rm -f -v "$node" >/dev/null
up "Creates again after the cluster is removed from outside"

platform verify
platform down
