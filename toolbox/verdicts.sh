# shellcheck shell=bash
# shellcheck disable=SC2154

last_check() {
  k -n appointments get releasechecks -o json |
    jq -r ".items | sort_by(.spec.startedAt) | last | $1 // \"none\""
}

verdict_is() { [ "$(last_check '"\(.spec.version) \(.status.verdict) \(.status.reason)"')" = "$*" ]; }

verdict_of_image() {
  k -n appointments get releasechecks -o json |
    jq -r --arg image "$1" '[.items[] | select(.spec.image == $image)] | sort_by(.spec.startedAt) | last | .status.verdict'
}

explain() { printf '    %s\n' "$(last_check .status.message)"; }

make_version() {
  local problem=$1 name="localhost/appointments-api:$1" digest
  docker build --quiet --provenance=false --tag "$name" --build-arg "GOOD=$good" --build-arg "PROBLEM=$problem" "$work/tests/versions" >/dev/null
  docker save "$name" | docker exec -i "$node" ctr -n k8s.io images import - >/dev/null
  docker image rm "$name" >/dev/null
  digest=$(docker exec "$node" ctr -n k8s.io images ls "name==$name" | awk 'NR == 2 { print $3 }')
  docker exec "$node" ctr -n k8s.io images tag --force "$name" "${name%:*}@$digest" >/dev/null
  printf '%s@%s' "$name" "$digest"
}

git_head() { gitea_curl "$gitea_api/repos/$repository/branches/main" | jq -r .commit.id; }

start_second_controller() {
  k -n sternway get deployment sternway -o json |
    jq '{apiVersion: "v1", kind: "Pod", metadata: {name: "sternway-second", namespace: "sternway"}, spec: .spec.template.spec}' |
    k apply -f - >/dev/null
  k -n sternway wait --for=condition=Ready pod/sternway-second --timeout=120s >/dev/null
}

stop_second_controller() { k -n sternway delete pod sternway-second --ignore-not-found --wait=false >/dev/null; }

return_to_good_version() {
  stop_second_controller || true
  change_image_in_git appointments "$good" >/dev/null || true
  close_gitea
}

verify_verdicts() {
  local good good_version missing broken crash slow head started
  take_lock
  open_gitea
  good=$(k -n appointments get deployment appointments -o jsonpath='{.spec.template.spec.containers[0].image}')
  good_version=$(running_version)
  [[ "$good" != localhost/* ]] || fail "a version of the tests is running. Publish a real one first."
  check 420 "Version $good_version is approved" verdict_is "$good_version" Passed Healthy
  explain

  say "Preparing the bad versions"
  broken=$(make_version broken)
  crash=$(make_version crash)
  slow=$(make_version slow)
  missing="localhost/appointments-api:missing@sha256:$(printf '%064d' 0)"
  trap return_to_good_version EXIT

  change_image_in_git appointments "$missing" >/dev/null
  check 60 "A new version opens a check" verdict_is missing Observing WaitingForCopies
  change_image_in_git appointments "$broken" >/dev/null
  check 180 "A version with errors is rejected" verdict_is broken Rejected TooManyErrors
  explain
  [ "$(verdict_of_image "$missing")" = Superseded ] || fail "the version that was replaced did not end as Superseded."
  printf 'ok  The version replaced before its verdict is Superseded\n'
  head=$(git_head)

  change_image_in_git appointments "$crash" >/dev/null
  check 240 "A version that falls is rejected" verdict_is crash Rejected CopiesRestart
  explain

  change_image_in_git appointments "$slow" >/dev/null
  head=$(git_head)
  check 300 "A slow version is rejected" verdict_is slow Rejected TooSlow
  explain
  [ "$(git_head)" = "$head" ] || fail "the controller changed Git, and in this part it only observes."
  printf 'ok  The controller did not change Git\n'

  change_image_in_git appointments "$good" >/dev/null
  check 120 "The good version returns" verdict_is "$good_version" Observing Measuring
  started=$(last_check .status.progress.windowStart)
  start_second_controller
  k -n sternway delete pod -l app.kubernetes.io/name=sternway >/dev/null
  sleep 20
  [ "$(last_check .status.progress.windowStart)" = "$started" ] || fail "the check started again with the controller."
  printf 'ok  The check continues after a restart, with two controllers\n'
  k -n appointments delete pod appointments-database-0 >/dev/null
  check 420 "A restart of the database is not its fault" verdict_is "$good_version" Passed Healthy
  explain
  stop_second_controller
  trap close_gitea EXIT
  say "All verdicts are right"
}
