terraform {
  required_version = ">= 1.11"

  required_providers {
    kind = {
      source  = "tehcyx/kind"
      version = "0.13.0"
    }
  }

  backend "local" {}
}

provider "kind" {}

resource "kind_cluster" "sternway" {
  name            = "sternway"
  node_image      = "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"
  kubeconfig_path = "/state/kubeconfig-external"
  wait_for_ready  = true

  kind_config {
    kind        = "Cluster"
    api_version = "kind.x-k8s.io/v1alpha4"

    networking {
      api_server_address = "127.0.0.1"
      api_server_port    = 4201
    }

    node {
      role = "control-plane"

      # With one node there is nobody to elect, and a slow disk would restart these components.
      kubeadm_config_patches = [
        yamlencode({
          kind = "ClusterConfiguration"
          controllerManager = {
            extraArgs = [
              { name = "enable-hostpath-provisioner", value = "true" },
              { name = "leader-elect", value = "false" },
            ]
          }
          scheduler = {
            extraArgs = [{ name = "leader-elect", value = "false" }]
          }
        })
      ]

      extra_port_mappings {
        listen_address = "127.0.0.1"
        host_port      = 4200
        container_port = 30080
      }
    }
  }
}
