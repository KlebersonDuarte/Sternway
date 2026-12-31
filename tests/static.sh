#!/usr/bin/env bash
set -euo pipefail
cd /work

echo "shell"
shellcheck -x toolbox/*.sh tests/*.sh
echo "terraform"
terraform fmt -check -recursive infra
echo "charts"
for chart in charts/gitea infra/bootstrap/root-application; do
  helm lint --strict "$chart" >/dev/null
  helm template check "$chart" --namespace check | kubeconform -strict -summary -ignore-missing-schemas -kubernetes-version 1.37.0
done
echo "image: sternway:000000000000" >/tmp/images.yaml
for application in platform/applications/*.yaml; do
  mapfile -t files < <(yq '.spec.source.helm.valueFiles[]' "$application")
  [ "${#files[@]}" -gt 0 ] || continue
  values=()
  for file in "${files[@]}"; do
    [ "$file" != /platform/images.yaml ] || file=/../tmp/images.yaml
    values+=(--values ".$file")
  done
  chart=$(yq .spec.source.path "$application")
  helm lint --strict "$chart" "${values[@]}" >/dev/null
  helm template "$(yq .metadata.name "$application")" "$chart" --namespace check "${values[@]}" |
    kubeconform -strict -summary -ignore-missing-schemas -kubernetes-version 1.37.0
done
kubeconform -strict -summary -ignore-missing-schemas platform
echo "external charts with our values"
render() {
  helm template check "$2" --repo "$1" --version "$3" --namespace check --values "$4" |
    kubeconform -strict -summary -ignore-missing-schemas -kubernetes-version 1.37.0
}
render https://argoproj.github.io/argo-helm argo-cd \
  "$(sed -n 's/^  version *= "\(.*\)"/\1/p' infra/bootstrap/argocd.tf)" infra/bootstrap/argocd-values.yaml
for application in platform/applications/*.yaml; do
  chart=$(yq '.spec.source.chart // ""' "$application")
  [ -n "$chart" ] || continue
  yq '.spec.source.helm.valuesObject // {}' "$application" >/tmp/values.yaml
  render "$(yq .spec.source.repoURL "$application")" "$chart" "$(yq .spec.source.targetRevision "$application")" /tmp/values.yaml
done
echo "commands"
bats tests
