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
