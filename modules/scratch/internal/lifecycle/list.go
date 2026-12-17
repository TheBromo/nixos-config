package lifecycle

import (
	"context"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Row is one line of `scrat list`. A row comes from a local record, from a
// labeled VM in GCP, or from both.
type Row struct {
	Name     string      `json:"name"`
	Phase    state.Phase `json:"phase,omitempty"`
	Zone     string      `json:"zone"`
	Instance string      `json:"instance"`
	// Cloud is the VM status that GCP reports, such as RUNNING, or
	// CloudMissing or CloudUnknown.
	Cloud     string `json:"cloud"`
	SSHAlias  string `json:"ssh_alias,omitempty"`
	LastError string `json:"last_error,omitempty"`
	// Untracked marks a labeled VM that has no local record. Owner then
	// says who created it.
	Untracked bool `json:"untracked,omitempty"`
	// Attached marks a VM that another machine created and this machine
	// attached to.
	Attached bool   `json:"attached,omitempty"`
	Owner    string `json:"owner,omitempty"`
}

// Values of Row.Cloud besides the statuses GCP reports.
const (
	// CloudMissing means the recorded VM no longer exists in GCP.
	CloudMissing = "missing"
	// CloudUnknown means the status could not be read, because the query
	// failed or the VM is in a project other than the default one.
	CloudUnknown = "unknown"
)

// List combines the local records with the labeled VMs in the default
// project. If the query to GCP fails, List still returns the local records,
// together with the error.

func (s *Service) List(ctx context.Context) ([]Row, error) {
	insts, err := s.Store.List()
	if err != nil {
		return nil, err
	}
	owned, cloudErr := s.Cloud.ListOwned(ctx, s.Defaults.Project)
	byID := map[string]OwnedVM{}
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
