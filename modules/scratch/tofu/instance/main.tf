# A single scratch VM. Its local state (~/.local/state/scratch/<name>/tofu)
# holds only this instance, and the boot disk is deleted together with it.
# Installing software on the VM and registering it with Rex are done later by
# the CLI over SSH, not by OpenTofu.

terraform {
  required_version = ">= 1.8"
  required_providers {
    google = {
      source = "hashicorp/google"
    }
  }
}

# Credentials come from GOOGLE_OAUTH_ACCESS_TOKEN, as in the foundation.
provider "google" {
  project = var.project
}

variable "project" {
  type = string
}

variable "zone" {
  type = string
}

variable "name" {
  type = string
}

variable "machine_type" {
  type = string
}

variable "image" {
  type        = string
  description = "Specific image self link, resolved once from the family at creation."
}

variable "disk_size_gb" {
  type = number
}

variable "disk_type" {
  type = string
}

variable "subnetwork" {
  type = string
}

variable "target_tag" {
  type = string
}

variable "labels" {
  type = map(string)
}

variable "oslogin" {
  type        = bool
  description = "Use OS Login instead of metadata SSH keys."
}

variable "ssh_keys" {
  type        = string
  default     = ""
  description = "Public keys in metadata format (USER:KEY), empty with OS Login."
}

resource "google_compute_instance" "vm" {
  name         = var.name
  zone         = var.zone
  machine_type = var.machine_type
  labels       = var.labels
  tags         = [var.target_tag]

  boot_disk {
    auto_delete = true
    initialize_params {
      image  = var.image
      size   = var.disk_size_gb
      type   = var.disk_type
      labels = var.labels
    }
  }

  network_interface {
    subnetwork = var.subnetwork
    # A temporary external IP, used only for outbound traffic. The firewall
    # lets in nothing but SSH through IAP.
    access_config {}
  }

  metadata = merge(
    {
      enable-oslogin = var.oslogin ? "TRUE" : "FALSE"
      # The guest agent publishes the VM's SSH host keys as guest attributes.
      # The CLI reads them from the Compute API and pins them, so it never has
      # to trust an unknown key on the first connection.
      enable-guest-attributes = "TRUE"
      block-project-ssh-keys  = "TRUE"
    },
    var.oslogin ? {} : { ssh-keys = var.ssh_keys },
  )

  shielded_instance_config {
    enable_secure_boot          = true
    enable_vtpm                 = true
    enable_integrity_monitoring = true
  }

  # There is no service_account block on purpose: the VM gets no Google
  # Cloud credentials of its own.

  allow_stopping_for_update = true
  deletion_protection       = false

  lifecycle {
    # The image is chosen once, at creation. A newer image in the family must
    # not replace the disk, which would wipe the VM.
    ignore_changes = [boot_disk[0].initialize_params[0].image]
  }
}

output "instance_id" {
  value = google_compute_instance.vm.instance_id
}

output "boot_disk" {
  value = google_compute_instance.vm.boot_disk[0].source
}
