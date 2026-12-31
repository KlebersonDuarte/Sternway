# shellcheck shell=bash
# shellcheck disable=SC2154

seconds_until() {
  local limit=$1 start=$SECONDS
  shift
  until "$@"; do
    [ $((SECONDS - start)) -lt "$limit" ] || return 1
    sleep 1
  done
  printf '%s' $((SECONDS - start))
}

check() {
  local limit=$1 description=$2 elapsed
  shift 2
  elapsed=$(seconds_until "$limit" "$@") || fail "$description: not true after $limit seconds"
  printf 'ok  %-58s %3s s\n' "$description" "$elapsed"
}

traefik_replicas_are() { [ "$(k -n traefik get deployment traefik -o jsonpath='{.spec.replicas}')" = "$1" ]; }

set_traefik_replicas_in_git() {
  local replicas=$1 copy
  copy=$(mktemp -d)
  git clone -q "http://127.0.0.1:3000/$repository.git" "$copy"
  sed -i "s/^          replicas: .*/          replicas: $replicas/" "$copy/platform/applications/traefik.yaml"
  git -C "$copy" -c user.name=operator -c user.email=operator@sternway.invalid commit -qam "test: use $replicas copies of Traefik"
  git -C "$copy" push -q origin HEAD:main
}

secret_is_absent_from_state() {
  local password
  password=$(k -n "$1" get secret "$2" -o jsonpath='{.data.password}')
  ! grep -qF -e "$password" -e "$(base64 -d <<<"$password")" "$state"/*.tfstate
}

api() {
  curl -fsS --max-time 10 -H 'Host: appointments.localhost' -H 'Content-Type: application/json' \
    "http://$node:30080$1" "${@:2}" 2>/dev/null
}

book_appointment() {
  local person day professional client
  person="verify-$(date +%s)-$RANDOM"
  day=$(date -d "@$(($(date +%s) + 30 * 86400))" +%F)
  professional=$(api /professionals -d '{"name":"Verification","work_days":[0,1,2,3,4,5,6]}' | jq -er .id)
  client=$(api /clients -d "{\"name\":\"Verification\",\"email\":\"$person@example.com\"}" | jq -er .id)
  api /appointments -d "{\"professional_id\":$professional,\"client_id\":$client,\"start\":\"${day}T09:00\"}" | jq -er .id
}

appointment_exists() { [ "$(api "/appointments/$1" | jq -r .status)" = scheduled ]; }

api_restarts() {
  k -n appointments get pods -l app.kubernetes.io/name=appointments \
    -o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount} {end}'
}

gitea_reaches() {
  k -n gitea exec gitea-0 -- nc -z -w 3 "$1" "$2" >/dev/null 2>&1
}

database_is_closed_to_others() {
  gitea_reaches appointments.appointments.svc.cluster.local 80 &&
    ! gitea_reaches appointments-database.appointments.svc.cluster.local 5432
}

verify() {
  local appointment restarts
  take_lock
  open_gitea

  check 30 "Argo CD answers at its address" address_answers argocd.localhost /healthz
  check 30 "Gitea answers at its address" address_answers git.localhost /api/healthz
  check 5 "Terraform state does not have the Git password" secret_is_absent_from_state gitea gitea-operator
  check 5 "Terraform state does not have the database password" secret_is_absent_from_state appointments appointments-database
  check 30 "The API answers at its address" address_answers appointments.localhost /readyz
  check 30 "Only the API reaches the database" database_is_closed_to_others

  appointment=$(book_appointment) || fail "the API did not book an appointment."
  restarts=$(api_restarts)
  k -n appointments delete pod appointments-database-0 >/dev/null
  check 180 "The appointment survives a restart of the database" appointment_exists "$appointment"
  [ "$(api_restarts)" = "$restarts" ] || fail "the API restarted because of the database: $restarts became $(api_restarts)"
  k -n appointments delete pods -l app.kubernetes.io/name=appointments >/dev/null
  check 180 "The appointment survives a restart of the API" appointment_exists "$appointment"

  k -n traefik scale deployment traefik --replicas=3 >/dev/null
  check 60 "A manual change returns to what Git says" traefik_replicas_are 1

  set_traefik_replicas_in_git 2
  check 60 "A commit reaches the cluster" traefik_replicas_are 2
  set_traefik_replicas_in_git 1
  check 60 "A second commit undoes the first" traefik_replicas_are 1

  say "All checks passed"
}
