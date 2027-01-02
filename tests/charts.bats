setup() {
  charts="$BATS_TEST_DIRNAME/../charts"
  environment="$BATS_TEST_DIRNAME/../environments/local"
}

service() { run helm template shop "$charts/web-service" --values "$environment/appointments.yaml" "$@"; }
database() { run helm template shop-database "$charts/postgres" --values "$environment/appointments-database.yaml" "$@"; }

@test "an image without digest is refused" {
  service --set image=ghcr.io/example/shop:1.0.0
  [ "$status" -ne 0 ]
  [[ "$output" == *image* ]]
}

@test "zero copies are refused" {
  service --set replicas=0
  [ "$status" -ne 0 ]
}

@test "an unknown value is refused" {
  service --set replica=3
  [ "$status" -ne 0 ]
  [[ "$output" == *replica* ]]
}

@test "an address outside this computer is refused" {
  service --set host=shop.example.com
  [ "$status" -ne 0 ]
}

@test "a database without clients is refused" {
  database --set 'clients=null'
  [ "$status" -ne 0 ]
}

@test "the measurements stay out of the public address" {
  service --set metricsPort=9100 --show-only templates/service.yaml
  [ "$status" -eq 0 ]
  [[ "$output" != *metrics* && "$output" != *9100* ]]
}

@test "an application without database and preparation needs no template change" {
  run helm template shop "$charts/web-service" --set host=shop.localhost \
    --set "image=example.com/shop:1.0.0@sha256:$(printf '%064d' 1)"
  [ "$status" -eq 0 ]
  [[ "$output" != *initContainers* && "$output" != *secretKeyRef* ]]
}

@test "each copy says its version and the beginning of its digest" {
  service --set "image=example.com:5000/shop:1.2.0-rc.1@sha256:abcdef0$(printf '%057d' 1)" --show-only templates/deployment.yaml
  [ "$status" -eq 0 ]
  [[ "$output" == *'app.kubernetes.io/version: "1.2.0-rc.1"'* ]]
  [[ "$output" == *'sternway/digest: "abcdef0"'* ]]
}

@test "a digest made only of numbers continues to be text" {
  service --set "image=example.com/shop:10@sha256:$(printf '%064d' 1)" --show-only templates/deployment.yaml
  [[ "$output" == *'version: "10"'* && "$output" == *'digest: "0000000"'* ]]
}

@test "a tag that cannot be a label is refused" {
  for tag in "$(printf 'a%.0s' {1..64})" 1.0.0- _next; do
    service --set "image=example.com/shop:$tag@sha256:$(printf '%064d' 1)"
    [ "$status" -ne 0 ]
  done
}

@test "Prometheus reads copies only in the declared namespaces" {
  run helm template observation "$charts/observation" --namespace observation --values "$environment/observation.yaml"
  [ "$status" -eq 0 ]
  [[ "$output" != *ClusterRole* ]]
  [ "$(grep -A3 '^kind: Role$' <<<"$output" | sed -n 's/^  namespace: //p' | tr '\n' ' ')" = "appointments sternway " ]
}

@test "the synthetic requests use only the image made from this code" {
  run helm template traffic "$charts/traffic" --values "$environment/appointments-traffic.yaml" --set image=sternway:latest
  [ "$status" -ne 0 ]
}

@test "the dashboard file is valid and cannot be edited" {
  jq -e '.uid == "versions" and .editable == false' "$charts/observation/dashboards/versions.json"
}

@test "the dashboard paints every version that the controller judged bad" {
  track=$(jq -r '.panels[] | select(.id == 2) | .targets[0].expr' "$charts/observation/dashboards/versions.json")
  reasons=$(sed -n '/^func wasBad/,/^}/p' "$BATS_TEST_DIRNAME/../internal/controller/returns.go" | grep slices.Contains | grep -o 'verdict\.[A-Z][A-Za-z]*' | sed 's/verdict\.//' | grep -vx Reason)
  [ "$(wc -w <<<"$reasons")" -ge 4 ]
  for reason in $reasons; do grep -qw "$reason" <<<"$track"; done
}

@test "the installed dashboard includes its header" {
  run helm template observation "$charts/observation" --namespace observation --values "$environment/observation.yaml"
  [ "$status" -eq 0 ]
  yq 'select(.kind == "ConfigMap") | .data."versions.json" | select(.)' <<<"$output" |
    jq -e '.panels[0].options.content | contains("<strong>Sternway</strong>")'
}

controller() { run helm template sternway "$charts/sternway" --namespace sternway --set image=sternway:0123456789ab "$@"; }

@test "the controller works only in the declared namespaces" {
  controller --set 'namespaces={shop,bakery}'
  [ "$status" -eq 0 ]
  [[ "$output" != *ClusterRole* && "$output" != *"resources: [secrets"* ]]
  [[ "$output" == *--namespaces=shop,bakery* ]]
  [ "$(grep -cE '^  namespace: (shop|bakery)$' <<<"$output")" -eq 4 ]
}

@test "a controller without applications is refused" {
  controller
  [ "$status" -ne 0 ]
}

@test "an application without a policy has no verdict" {
  service --set release=null
  [ "$status" -eq 0 ]
  [[ "$output" != *ReleasePolicy* ]]
  service
  [[ "$output" == *"kind: ReleasePolicy"* ]]
}

@test "Argo CD never gives up on an application" {
  for file in "$BATS_TEST_DIRNAME"/../platform/applications/*.yaml; do
    [ "$(yq '.spec.syncPolicy.retry.limit' "$file")" = -1 ]
    [ "$(yq '.spec.syncPolicy.retry.refresh' "$file")" = true ]
  done
}

@test "the mark of a changed database arrives with the version" {
  service
  [[ "$output" != *irreversible* ]]
  service --set irreversible=true
  [ "$(yq 'select(.kind == "Deployment") | .metadata.annotations."sternway.internal/irreversible"' <<<"$output")" = true ]
  service --set-string irreversible=maybe
  [ "$status" -ne 0 ]
}

@test "the automatic return is a choice of each application" {
  service
  [ "$(yq 'select(.kind == "ReleasePolicy") | .spec.rollback.file' <<<"$output")" = environments/local/appointments.yaml ]
  service --set release.rollback=null
  [ "$status" -eq 0 ]
  [ "$(yq 'select(.kind == "ReleasePolicy") | .spec.rollback' <<<"$output")" = null ]
  service --set release.rollback.file=platform/images.yaml
  [ "$status" -ne 0 ]
}

@test "the controller starts without a token of Git" {
  controller --set 'namespaces={shop}'
  [ "$(yq 'select(.kind == "Deployment") | .spec.template.spec.volumes[0].secret.optional' <<<"$output")" = true ]
}
