terraform {
  required_providers {
    kubernetes = {
      source = "hashicorp/kubernetes"
    }
  }
}

variable "name" { type = string }
variable "owner" { type = string }
variable "env" { type = string }

resource "kubernetes_namespace" "this" {
  metadata {
    name = "${var.name}-${var.env}"
    labels = {
      owner      = var.owner
      env        = var.env
      managed-by = "terraform"
    }
  }
}

resource "kubernetes_resource_quota" "this" {
  metadata {
    name      = "default-quota"
    namespace = kubernetes_namespace.this.metadata[0].name
  }
  spec {
    hard = {
      "requests.cpu"    = "1"
      "requests.memory" = "1Gi"
      "pods"            = "10"
    }
  }
}

output "namespace" {
  value = kubernetes_namespace.this.metadata[0].name
}
