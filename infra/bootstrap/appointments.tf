resource "kubernetes_namespace_v1" "appointments" {
  metadata {
    name = "appointments"
    labels = {
      "pod-security.kubernetes.io/enforce" = "restricted"
    }
  }
}

ephemeral "random_password" "appointments_database" {
  length  = 32
  special = false
}

resource "kubernetes_secret_v1" "appointments_database" {
  metadata {
    name      = "appointments-database"
    namespace = kubernetes_namespace_v1.appointments.metadata[0].name
  }

  data_wo = {
    password = ephemeral.random_password.appointments_database.result
    url      = "postgresql+psycopg://appointments:${ephemeral.random_password.appointments_database.result}@appointments-database:5432/appointments"
  }
  data_wo_revision = 1
}
