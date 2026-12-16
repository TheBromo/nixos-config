package lifecycle

import (
	"context"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Row is one line of `scratch list`.
type Row struct {
	Name     string      `json:"name"`
	Phase    state.Phase `json:"phase,omitempty"`
	Zone     string      `json:"zone"`
	Instance string      `json:"instance"`
	// Cloud is the live VM status, "missing" or "unknown".
	Cloud     string `json:"cloud"`
	SSHAlias  string `json:"ssh_alias,omitempty"`
	LastError string `json:"last_error,omitempty"`
	// Untracked marks a labeled VM without a local record; Owner says whose.
	Untracked bool `json:"untracked,omitempty"`
	// Attached marks a VM created on another machine.
	Attached bool   `json:"attached,omitempty"`
	Owner    string `json:"owner,omitempty"`
}

// Cloud status spellings beyond the GCE ones.
const (
	CloudMissing = "missing"
	CloudUnknown = "unknown"
)

// List merges the local records with the labeled VMs in the default project.
// A failed cloud query still lists the local records.
func (s *Service) List(ctx context.Context) ([]Row, error) {
	insts, err := s.Store.List()
	if err != nil {
		return nil, err
	}
	owned, cloudErr := s.Cloud.ListOwned(ctx, s.Defaults.Project)
	byID := map[string]Owned{}
	for _, o := range owned {
		byID[o.ID] = o
	}
	var rows []Row
	for _, inst := range insts {
		row := Row{
			Name: inst.Name, Phase: inst.Phase, Zone: inst.Spec.Zone, Instance: inst.InstanceName,
			SSHAlias: inst.SSHAlias, LastError: inst.LastError, Cloud: CloudUnknown, Attached: inst.Attached,
		}
		if cloudErr == nil && inst.Spec.Project == s.Defaults.Project {
			if o, ok := byID[inst.InstanceID]; ok && inst.InstanceID != "" {
				row.Cloud = o.Status
				delete(byID, inst.InstanceID)
			} else {
				row.Cloud = CloudMissing
			}
		}
		rows = append(rows, row)
	}
	for _, o := range owned {
		if _, left := byID[o.ID]; left {
			rows = append(rows, Row{Name: o.ScratchName, Zone: o.Zone, Instance: o.Name, Cloud: o.Status, Untracked: true, Owner: o.Owner})
		}
	}
	return rows, cloudErr
}
