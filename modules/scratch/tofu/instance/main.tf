# One scratch VM. Its local state (~/.local/state/scratch/<name>/tofu) owns
# exactly this instance; the boot disk is auto-deleted with it. Bootstrap and
# registration are done by the CLI over SSH, not by provisioners.

terraform {
  required_version = ">= 1.8"
  required_providers {
    google = {
      source = "hashicorp/google"
    }
  }
}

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
    # Ephemeral external IP for outbound traffic only; the firewall admits
    # nothing but IAP.
    access_config {}
  }

  metadata = merge(
    {
      enable-oslogin = var.oslogin ? "TRUE" : "FALSE"
      # The guest agent publishes the SSH host keys as guest attributes, so
      # the CLI can pin them from the API instead of trusting on first use.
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

  # No service_account block: the VM gets no Google credentials unless that is
  # added deliberately.

  allow_stopping_for_update = true
  deletion_protection       = false

  lifecycle {
    # The image is resolved once; never recreate the disk for a newer one.
    ignore_changes = [boot_disk[0].initialize_params[0].image]
  }
}

output "instance_id" {
  value = google_compute_instance.vm.instance_id
}

output "boot_disk" {
  value = google_compute_instance.vm.boot_disk[0].source
}
