terraform {
  required_providers {
    kubernetes = {
      source = "hashicorp/kubernetes"
    }
  }
}

provider "kubernetes" {
  config_path    = "~/.kube/config"
  config_context = "kind-dev"
}

module "orders_service" {
  source = "./modules/service-namespace"
  name   = "orders-api"
  owner  = "shantanu"
  env    = "dev"
}
