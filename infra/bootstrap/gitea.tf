resource "kubernetes_namespace_v1" "gitea" {
  metadata {
    name = "gitea"
    labels = {
      "pod-security.kubernetes.io/enforce" = "restricted"
    }
  }
}

ephemeral "random_password" "gitea_operator" {
  length  = 32
  special = false
}

resource "kubernetes_secret_v1" "gitea_operator" {
  metadata {
    name      = "gitea-operator"
    namespace = kubernetes_namespace_v1.gitea.metadata[0].name
  }

  data_wo = {
    password = ephemeral.random_password.gitea_operator.result
  }
  data_wo_revision = 1
}

resource "helm_release" "gitea" {
  upgrade_install = true
  name            = "gitea"
  namespace       = kubernetes_namespace_v1.gitea.metadata[0].name
  chart           = "${path.module}/../../charts/gitea"
  timeout         = 900

  depends_on = [kubernetes_secret_v1.gitea_operator]
}
