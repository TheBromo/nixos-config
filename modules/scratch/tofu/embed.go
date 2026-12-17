// Package tofu embeds the OpenTofu configurations into the scrat binary, so
// each build always applies the configurations from its own revision.
package tofu

import "embed"

// Foundation is the configuration of the shared network that all scratch
// VMs use: a VPC network, one subnet per region, and a firewall rule that
// allows SSH only from Identity-Aware Proxy (IAP).
//
//go:embed foundation/*.tf
var Foundation embed.FS

// Instance is the configuration of one scratch VM and its boot disk, which
// GCP deletes together with the VM.
//
//go:embed instance/*.tf
var Instance embed.FS
