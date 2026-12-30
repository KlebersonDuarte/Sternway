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

address_answers() { curl -fsS -o /dev/null -H "Host: $1" "http://$node:30080$2" 2>/dev/null; }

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
  password=$(k -n gitea get secret gitea-operator -o jsonpath='{.data.password}')
  ! grep -qF -e "$password" -e "$(base64 -d <<<"$password")" "$state"/*.tfstate
}

verify() {
  take_lock
  open_gitea

  check 30 "Argo CD answers at its address" address_answers argocd.localhost /healthz
  check 30 "Gitea answers at its address" address_answers git.localhost /api/healthz
  check 5 "Terraform state does not have the Git password" secret_is_absent_from_state

  k -n traefik scale deployment traefik --replicas=3 >/dev/null
  check 60 "A manual change returns to what Git says" traefik_replicas_are 1

  set_traefik_replicas_in_git 2
  check 60 "A commit reaches the cluster" traefik_replicas_are 2
  set_traefik_replicas_in_git 1
  check 60 "A second commit undoes the first" traefik_replicas_are 1

  say "All checks passed"
}
