# Shared network for all scratch VMs of this operator. Owned by the scratch CLI
# through its own local state (~/.local/state/scratch/_foundation); individual
# `scratch down` runs never touch it. Every machine has its own state, so a
# machine that finds the network already created imports it (var.adopt).
#
# SSH is only reachable through Identity-Aware Proxy TCP forwarding. Each VM
# gets an ephemeral external IP for outbound package and cache downloads; no
# inbound port is open to the internet.

terraform {
  required_version = ">= 1.8"
  required_providers {
    google = {
      source = "hashicorp/google"
    }
  }
}

# Credentials come from GOOGLE_OAUTH_ACCESS_TOKEN, a short-lived token the CLI
# takes from gcloud for each run. It is never written to the state.
provider "google" {
  project = var.project
}

variable "project" {
  type = string
}

variable "network" {
  type        = string
  description = "Name of the VPC, also the prefix of its subnets and firewall."
}

variable "subnets" {
  type        = map(string)
  description = "Region => IPv4 CIDR. Regions are only ever added."
}

variable "target_tag" {
  type        = string
  description = "Network tag carried by every scratch VM."
}

variable "adopt" {
  type = object({
    network  = bool
    firewall = bool
    subnets  = list(string)
  })
  default     = { network = false, firewall = false, subnets = [] }
  description = "Existing scratch resources missing from this state (created from another machine) to import. The CLI checks they are scratch's before listing them."
}

import {
  for_each = var.adopt.network ? toset([var.network]) : toset([])
  to       = google_compute_network.scratch
  id       = "projects/${var.project}/global/networks/${each.value}"
}

import {
  for_each = toset(var.adopt.subnets)
  to       = google_compute_subnetwork.scratch[each.value]
  id       = "projects/${var.project}/regions/${each.value}/subnetworks/${var.network}-${each.value}"
}

import {
  for_each = var.adopt.firewall ? toset(["${var.network}-iap-ssh"]) : toset([])
  to       = google_compute_firewall.iap_ssh
  id       = "projects/${var.project}/global/firewalls/${each.value}"
}

locals {
  # Google's documented source range for IAP TCP forwarding.
  iap_source_range = "35.235.240.0/20"
}

resource "google_compute_network" "scratch" {
  name                    = var.network
  description             = "Scratch VMs, owned by the scratch CLI of nixos-config."
  auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "scratch" {
  for_each = var.subnets

  name          = "${var.network}-${each.key}"
  region        = each.key
  network       = google_compute_network.scratch.id
  ip_cidr_range = each.value
}

resource "google_compute_firewall" "iap_ssh" {
  name        = "${var.network}-iap-ssh"
  description = "SSH to scratch VMs, only through IAP TCP forwarding."
  network     = google_compute_network.scratch.id
  direction   = "INGRESS"

  source_ranges = [local.iap_source_range]
  target_tags   = [var.target_tag]

  allow {
    protocol = "tcp"
    ports    = ["22"]
  }
}

output "subnetworks" {
  value = { for region, subnet in google_compute_subnetwork.scratch : region => subnet.self_link }
}
