terraform {
  required_version = ">= 1.11"

  required_providers {
    helm = {
      source  = "hashicorp/helm"
      version = "3.3.0"
    }
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "3.6.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "3.9.1"
    }
  }

  backend "local" {}
}

variable "kubeconfig" {
  type        = string
  description = "Path of the kubeconfig that reaches the cluster from the toolbox network."
}

locals {
  context = "kind-sternway"
}

provider "kubernetes" {
  config_path    = var.kubeconfig
  config_context = local.context
}

provider "helm" {
  kubernetes = {
    config_path    = var.kubeconfig
    config_context = local.context
  }
}
