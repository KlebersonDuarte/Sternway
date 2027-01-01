resource "kubernetes_namespace_v1" "argocd" {
  metadata {
    name = "argocd"
    labels = {
      "pod-security.kubernetes.io/enforce" = "restricted"
    }
  }
}

resource "helm_release" "argocd" {
  upgrade_install = true
  name            = "argocd"
  namespace       = kubernetes_namespace_v1.argocd.metadata[0].name
  repository      = "https://argoproj.github.io/argo-helm"
  chart           = "argo-cd"
  version         = "10.21.1"
  timeout         = 900
  values          = [file("${path.module}/argocd-values.yaml")]
}

resource "helm_release" "root_application" {
  upgrade_install = true
  name            = "root-application"
  namespace       = kubernetes_namespace_v1.argocd.metadata[0].name
  chart           = "${path.module}/root-application"

  # Helm compares only the chart version, so a changed template would not reach an existing cluster.
  values = [yamlencode({ templateHash = filesha256("${path.module}/root-application/templates/application.yaml") })]

  depends_on = [helm_release.argocd]
}
