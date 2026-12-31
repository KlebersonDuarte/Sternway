#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

readonly other="${1:?use: tests/publication.sh <another image of the API, with digest>}"
broken="${other%@*}@sha256:$(printf '%064d' 0)"
original=$(sed -n 's/^image: //p' environments/local/appointments.yaml)
readonly address=http://appointments.localhost:4200/professionals
answers=$(mktemp)

platform() { docker compose run --rm -T platform "$@"; }

api_pods() {
  platform kubectl -n appointments get pods -l app.kubernetes.io/name=appointments -o "jsonpath=$1" | tail -n 1
}

only_runs() {
  local images
  images=$(api_pods '{range .items[*]}{.spec.containers[0].image}{" "}{.status.containerStatuses[0].ready}{";"}{end}')
  [ "$images" = "$1 true;$1 true;" ]
}

cannot_download() {
  api_pods '{.items[*].status.initContainerStatuses[*].state.waiting.reason}' | grep -qE 'ErrImagePull|ImagePullBackOff'
}

seconds_until() {
  local limit=$1 start=$SECONDS
  shift
  until "$@"; do
    [ $((SECONDS - start)) -lt "$limit" ] || { echo "error: $* not true after $limit seconds" >&2; return 1; }
    sleep 1
  done
  echo $((SECONDS - start))
}

ask_without_stopping() {
  while :; do
    curl -s -o /dev/null -m 10 -w '%{http_code}\n' "$address" >>"$answers" || true
    sleep 0.1
  done
}

seconds_until 60 only_runs "$original" >/dev/null
ask_without_stopping &
trap 'kill %1 2>/dev/null || true; rm -f "$answers"' EXIT

platform publish appointments "$other" >/dev/null
elapsed=$(seconds_until 60 only_runs "$other")
echo "ok  A commit replaces both copies in $elapsed s"

platform publish appointments "$broken" >/dev/null
seconds_until 90 cannot_download >/dev/null
sleep 10
platform publish appointments "$original" >/dev/null
elapsed=$(seconds_until 90 only_runs "$original")
echo "ok  An image that does not exist is undone by a commit in $elapsed s"

kill %1
total=$(wc -l <"$answers")
failed=$(grep -cv '^200$' "$answers" || true)
[ "$total" -ge 200 ] || { echo "error: only $total requests were made"; exit 1; }
[ "$failed" -eq 0 ] || { echo "error: $failed of $total requests failed"; sort "$answers" | uniq -c; exit 1; }
echo "ok  $total requests during the exchanges, none failed"
