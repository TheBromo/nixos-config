// Package tofu embeds the OpenTofu configurations, so a scratch binary always
// applies the definitions of its own revision.
package tofu

import "embed"

// Foundation is the shared scratch network: VPC, subnets and IAP firewall.
//
//go:embed foundation/*.tf
var Foundation embed.FS

// Instance is one scratch VM with its auto-deleting boot disk.
//
//go:embed instance/*.tf
var Instance embed.FS
