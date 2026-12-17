package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/state"
	"github.com/thebromo/nixos-config/scratch/tofu"
)

// requiredPermissions are checked before anything is created, so a missing
// role fails fast instead of halfway through an apply.
var requiredPermissions = []string{
	"compute.instances.create",
	"compute.instances.delete",
	"compute.instances.get",
	"compute.instances.setMetadata",
	"compute.instances.setLabels",
	"compute.instances.getGuestAttributes",
	"compute.disks.create",
	"compute.disks.get",
	"compute.networks.create",
	"compute.networks.get",
	"compute.subnetworks.create",
	"compute.subnetworks.use",
	"compute.subnetworks.useExternalIp",
	"compute.firewalls.create",
	"compute.firewalls.get",
	"iap.tunnelInstances.accessViaIAP",
}

// ErrMissingPermissions lists IAM permissions the operator lacks.
var ErrMissingPermissions = errors.New("missing IAM permissions")

// ErrWouldReplace means applying would delete an existing VM.
var ErrWouldReplace = errors.New("applying would delete or replace the existing VM; rerun with --replace to allow it")

// ErrQuota means the region has too few free vCPUs.
var ErrQuota = errors.New("not enough CPU quota")

// Cloud implements lifecycle.Cloud.
type Cloud struct {
	Runner run.Runner
	Tokens *Tokens
	Gcloud string
	Tofu   string
	HTTP   *http.Client
	// QuotaProject is billed for API requests; usually the scratch project.
	QuotaProject string
	// Sleep waits between API retries.
	Sleep func(ctx context.Context, d time.Duration) error
}

var _ lifecycle.Cloud = (*Cloud)(nil)

func (c *Cloud) api() api {
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return api{http: client, tokens: c.Tokens, quotaProject: c.QuotaProject, sleep: c.Sleep}
}

// CheckAccess implements lifecycle.Cloud.
func (c *Cloud) CheckAccess(ctx context.Context, project string) (lifecycle.Policy, error) {
	out, err := c.Runner.Run(ctx, run.Command{Name: c.Gcloud, Args: []string{"config", "get", "account"}, Quiet: true})
	if err != nil {
		return lifecycle.Policy{}, fmt.Errorf("reading the gcloud account: %w", err)
	}
	policy := lifecycle.Policy{Operator: strings.TrimSpace(string(out))}
	if policy.Operator == "" {
		return policy, ErrNoCredentials
	}
	missing, err := c.api().missingPermissions(ctx, project, requiredPermissions)
	if err != nil {
		return policy, fmt.Errorf("checking permissions on %s: %w", project, err)
	}
	if len(missing) > 0 {
		return policy, fmt.Errorf("%w on %s: %s", ErrMissingPermissions, project, strings.Join(missing, ", "))
	}
	enforced, err := c.api().booleanPolicyEnforced(ctx, project, "constraints/compute.requireOsLogin")
	if err != nil {
		return policy, fmt.Errorf("reading the OS Login policy: %w", err)
	}
	proj, err := c.api().project(ctx, project)
	if err != nil {
		return policy, fmt.Errorf("reading project metadata: %w", err)
	}
	for _, item := range proj.CommonInstanceMetadata.Items {
		// Instance metadata can turn OS Login off unless the org policy
		// enforces it; the project value is still respected as intent.
		if item.Key == "enable-oslogin" && strings.EqualFold(item.Value, "true") {
			enforced = true
		}
	}
	policy.OSLoginEnforced = enforced
	return policy, nil
}

// OSLoginAccount implements lifecycle.Cloud.
func (c *Cloud) OSLoginAccount(ctx context.Context, project string) (state.Account, error) {
	out, err := c.Runner.Run(ctx, run.Command{Name: c.Gcloud, Args: []string{"compute", "os-login", "describe-profile", "--project", project, "--format=json"}, Quiet: true})
	if err != nil {
		return state.Account{}, fmt.Errorf("reading the OS Login profile: %w", err)
	}
	var profile struct {
		PosixAccounts []struct {
			Primary       bool   `json:"primary"`
			Username      string `json:"username"`
			HomeDirectory string `json:"homeDirectory"`
		} `json:"posixAccounts"`
	}
	if err := json.Unmarshal(out, &profile); err != nil {
		return state.Account{}, fmt.Errorf("decoding the OS Login profile: %w", err)
	}
	for _, a := range profile.PosixAccounts {
		if a.Primary || len(profile.PosixAccounts) == 1 {
			return state.Account{Mode: state.AccountOSLogin, User: a.Username, Home: a.HomeDirectory}, nil
		}
	}
	return state.Account{}, errors.New("the OS Login profile has no POSIX account yet; it is created on the first SSH login to any OS Login VM")
}

// PrepareCreate implements lifecycle.Cloud.
func (c *Cloud) PrepareCreate(ctx context.Context, spec *state.Spec, d lifecycle.Defaults) error {
	image, err := c.api().imageFromFamily(ctx, d.ImageProject, d.ImageFamily)
	if err != nil {
		return fmt.Errorf("resolving image family %s/%s: %w", d.ImageProject, d.ImageFamily, err)
	}
	spec.Image = image
	cpus, err := c.api().machineCPUs(ctx, spec.Project, spec.Zone, spec.MachineType)
	if err != nil {
		return fmt.Errorf("machine type %s in %s: %w", spec.MachineType, spec.Zone, err)
	}
	quotas, err := c.api().regionQuotas(ctx, spec.Project, spec.Region())
	if err != nil {
		return fmt.Errorf("reading quota of %s: %w", spec.Region(), err)
	}
	for _, q := range quotas {
		if q.Metric == "CPUS" && q.Limit-q.Usage < float64(cpus) {
			return fmt.Errorf("%w in %s: %d needed, %.0f of %.0f in use", ErrQuota, spec.Region(), cpus, q.Usage, q.Limit)
		}
	}
	return nil
}

type foundationVars struct {
	Project   string            `json:"project"`
	Network   string            `json:"network"`
	Subnets   map[string]string `json:"subnets"`
	TargetTag string            `json:"target_tag"`
	Adopt     adoption          `json:"adopt"`
}

// adoption lists existing resources the state lacks, to import.
type adoption struct {
	Network  bool     `json:"network"`
	Firewall bool     `json:"firewall"`
	Subnets  []string `json:"subnets"`
}

// Descriptions the foundation configuration sets; an existing network or
// firewall without them is not scratch's and is never adopted.
const (
	networkDescription  = "Scratch VMs, owned by the scratch CLI of nixos-config."
	firewallDescription = "SSH to scratch VMs, only through IAP TCP forwarding."
)

// ErrForeignNetwork means a network or firewall with scratch's name exists
// but was not created by scratch.
var ErrForeignNetwork = errors.New("exists but was not created by scratch")

// LiveSubnets implements lifecycle.Cloud.
func (c *Cloud) LiveSubnets(ctx context.Context, project, network string) (map[string]string, error) {
	if _, err := c.ownedNetwork(ctx, project, network); err != nil {
		return nil, err
	}
	subs, err := c.api().subnetworks(ctx, project, network)
	if err != nil {
		return nil, fmt.Errorf("listing the subnetworks of %s: %w", network, err)
	}
	out := map[string]string{}
	for _, sub := range subs {
		region := path.Base(sub.Region)
		if sub.Name == network+"-"+region {
			out[region] = sub.IPCidrRange
		}
	}
	return out, nil
}

// ownedNetwork reports whether the network exists, failing if it is not
// scratch's.
func (c *Cloud) ownedNetwork(ctx context.Context, project, network string) (bool, error) {
	n, err := c.api().network(ctx, project, network)
	switch {
	case errors.Is(err, ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("reading network %s: %w", network, err)
	case n.Description != networkDescription:
		return false, fmt.Errorf("network %s %w (description %q); scratch leaves it alone", network, ErrForeignNetwork, n.Description)
	}
	return true, nil
}

// adoption finds the foundation resources that exist in the project but not
// in the local state: another machine created them.
func (c *Cloud) adoption(ctx context.Context, dir string, f state.Foundation) (adoption, error) {
	a := adoption{Subnets: []string{}}
	managed, err := c.stateAddresses(ctx, dir)
	if err != nil {
		return a, err
	}
	if !managed["google_compute_network.scratch"] {
		if a.Network, err = c.ownedNetwork(ctx, f.Project, f.Network); err != nil {
			return a, err
		}
	}
	if !managed["google_compute_firewall.iap_ssh"] {
		name := f.Network + "-iap-ssh"
		fw, err := c.api().firewall(ctx, f.Project, name)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return a, fmt.Errorf("reading firewall %s: %w", name, err)
		case fw.Description != firewallDescription:
			return a, fmt.Errorf("firewall %s %w (description %q); scratch leaves it alone", name, ErrForeignNetwork, fw.Description)
		default:
			a.Firewall = true
		}
	}
	live, err := c.api().subnetworks(ctx, f.Project, f.Network)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return a, fmt.Errorf("listing the subnetworks of %s: %w", f.Network, err)
	}
	for _, sub := range live {
		region := path.Base(sub.Region)
		if _, wanted := f.Subnets[region]; wanted && sub.Name == f.Network+"-"+region &&
			!managed[fmt.Sprintf("google_compute_subnetwork.scratch[%q]", region)] {
			a.Subnets = append(a.Subnets, region)
		}
	}
	return a, nil
}

// stateAddresses lists the resources in the local state; none without one.
func (c *Cloud) stateAddresses(ctx context.Context, dir string) (map[string]bool, error) {
	addresses := map[string]bool{}
	if _, err := os.Stat(filepath.Join(dir, "terraform.tfstate")); errors.Is(err, os.ErrNotExist) {
		return addresses, nil
	}
	out, err := c.tofu(ctx, dir, true, "show", "-json")
	if err != nil {
		return nil, err
	}
	var st struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Address string `json:"address"`
				} `json:"resources"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, fmt.Errorf("decoding the foundation state: %w", err)
	}
	for _, r := range st.Values.RootModule.Resources {
		addresses[r.Address] = true
	}
	return addresses, nil
}

// ApplyFoundation implements lifecycle.Cloud. It imports what another
// machine created and refuses any plan that deletes or replaces something:
// the network is shared by every VM.
func (c *Cloud) ApplyFoundation(ctx context.Context, dir string, f state.Foundation) (map[string]string, error) {
	vars := foundationVars{Project: f.Project, Network: f.Network, Subnets: f.Subnets, TargetTag: lifecycle.TargetTag, Adopt: adoption{Subnets: []string{}}}
	if err := c.prepare(ctx, dir, tofu.Foundation, "foundation", vars); err != nil {
		return nil, err
	}
	adopt, err := c.adoption(ctx, dir, f)
	if err != nil {
		return nil, err
	}
	vars.Adopt = adopt
	if err := c.writeVars(dir, vars); err != nil {
		return nil, err
	}
	if _, err := c.tofu(ctx, dir, false, "plan", "-var-file="+varsFile, "-out="+planFile); err != nil {
		return nil, err
	}
	destructive, err := c.planDeletes(ctx, dir)
	if err != nil {
		return nil, err
	}
	if destructive {
		return nil, ErrFoundationWouldChange
	}
	if _, err := c.tofu(ctx, dir, false, "apply", "-auto-approve", planFile); err != nil {
		return nil, err
	}
	var subnets map[string]string
	if err := c.output(ctx, dir, "subnetworks", &subnets); err != nil {
		return nil, err
	}
	return subnets, nil
}

// ErrFoundationWouldChange means applying would delete or replace part of
// the shared network.
var ErrFoundationWouldChange = errors.New("applying would delete or replace part of the shared scratch network; check the plan in the log")

type instanceVars struct {
	Project     string            `json:"project"`
	Zone        string            `json:"zone"`
	Name        string            `json:"name"`
	MachineType string            `json:"machine_type"`
	Image       string            `json:"image"`
	DiskSizeGB  int               `json:"disk_size_gb"`
	DiskType    string            `json:"disk_type"`
	Subnetwork  string            `json:"subnetwork"`
	TargetTag   string            `json:"target_tag"`
	Labels      map[string]string `json:"labels"`
	OSLogin     bool              `json:"oslogin"`
	SSHKeys     string            `json:"ssh_keys"`
}

// ApplyInstance implements lifecycle.Cloud.
func (c *Cloud) ApplyInstance(ctx context.Context, dir string, in lifecycle.InstanceInput, allowReplace bool) (lifecycle.Applied, error) {
	inst := in.Instance
	vars := instanceVars{
		Project: inst.Spec.Project, Zone: inst.Spec.Zone, Name: inst.InstanceName,
		MachineType: inst.Spec.MachineType, Image: inst.Spec.Image,
		DiskSizeGB: inst.Spec.DiskSizeGB, DiskType: inst.Spec.DiskType,
		Subnetwork: in.Subnetwork, TargetTag: lifecycle.TargetTag, Labels: in.Labels,
		OSLogin: inst.Account.Mode == state.AccountOSLogin,
	}
	if !vars.OSLogin {
		vars.SSHKeys = inst.Account.User + ":" + strings.TrimSpace(in.PublicKey)
	}
	if err := c.prepare(ctx, dir, tofu.Instance, "instance", vars); err != nil {
		return lifecycle.Applied{}, err
	}
	if _, err := c.tofu(ctx, dir, false, "plan", "-var-file="+varsFile, "-out="+planFile); err != nil {
		return lifecycle.Applied{}, err
	}
	if !allowReplace {
		destructive, err := c.planDeletes(ctx, dir)
		if err != nil {
			return lifecycle.Applied{}, err
		}
		if destructive {
			return lifecycle.Applied{}, ErrWouldReplace
		}
	}
	if _, err := c.tofu(ctx, dir, false, "apply", "-auto-approve", planFile); err != nil {
		return lifecycle.Applied{}, err
	}
	var applied lifecycle.Applied
	if err := c.output(ctx, dir, "instance_id", &applied.InstanceID); err != nil {
		return applied, err
	}
	if err := c.output(ctx, dir, "boot_disk", &applied.BootDisk); err != nil {
		return applied, err
	}
	return applied, nil
}

// DestroyInstance implements lifecycle.Cloud.
func (c *Cloud) DestroyInstance(ctx context.Context, dir string) error {
	// The vars file written by the last apply is reused, so destroy needs
	// nothing but the directory.
	if err := c.init(ctx, dir); err != nil {
		return err
	}
	_, err := c.tofu(ctx, dir, false, "destroy", "-auto-approve", "-var-file="+varsFile)
	return err
}

// Observe implements lifecycle.Cloud.
func (c *Cloud) Observe(ctx context.Context, inst state.Instance) (lifecycle.Observation, error) {
	var obs lifecycle.Observation
	r, err := c.api().instance(ctx, inst.Spec.Project, inst.Spec.Zone, inst.InstanceName)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return obs, err
	default:
		obs.Exists, obs.ID, obs.Status, obs.Generation = true, r.ID, r.Status, r.Labels[lifecycle.LabelGeneration]
	}
	disk := path.Base(inst.BootDisk)
	if inst.BootDisk == "" {
		// The boot disk is named after the instance by default.
		disk = inst.InstanceName
	}
	switch err := c.api().disk(ctx, inst.Spec.Project, inst.Spec.Zone, disk); {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return obs, err
	default:
		obs.DiskExists = true
	}
	return obs, nil
}

// HostKeys implements lifecycle.Cloud.
func (c *Cloud) HostKeys(ctx context.Context, inst state.Instance) ([]string, error) {
	return c.api().hostKeys(ctx, inst.Spec.Project, inst.Spec.Zone, inst.InstanceName)
}

// ListOwned implements lifecycle.Cloud.
func (c *Cloud) ListOwned(ctx context.Context, project string) ([]lifecycle.Owned, error) {
	rs, err := c.api().listOwned(ctx, project, lifecycle.LabelName)
	if err != nil {
		return nil, err
	}
	var out []lifecycle.Owned
	for _, r := range rs {
		if r.Labels[lifecycle.LabelManagedBy] != lifecycle.ManagedByValue {
			continue
		}
		out = append(out, lifecycle.Owned{
			Name: r.Name, Zone: path.Base(r.Zone), ID: r.ID, Status: r.Status,
			ScratchName: r.Labels[lifecycle.LabelName], Owner: r.Labels[lifecycle.LabelOwner],
		})
	}
	return out, nil
}

// Describe implements lifecycle.Cloud. The VM must carry the scratch labels
// for name and have the matching instance name; anything else is not ours.
func (c *Cloud) Describe(ctx context.Context, project, name string) (lifecycle.Remote, error) {
	rs, err := c.api().listOwned(ctx, project, lifecycle.LabelName)
	if err != nil {
		return lifecycle.Remote{}, err
	}
	var found []instanceResource
	for _, r := range rs {
		if r.Labels[lifecycle.LabelManagedBy] == lifecycle.ManagedByValue && r.Labels[lifecycle.LabelName] == name &&
			r.Name == lifecycle.InstancePrefix+name {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return lifecycle.Remote{}, fmt.Errorf("%w in %s: %s", lifecycle.ErrNoRemote, project, name)
	case 1:
	default:
		var zones []string
		for _, r := range found {
			zones = append(zones, path.Base(r.Zone))
		}
		return lifecycle.Remote{}, fmt.Errorf("%s exists in several zones of %s (%s)", name, project, strings.Join(zones, ", "))
	}
	r := found[0]
	remote := lifecycle.Remote{
		Owned: lifecycle.Owned{
			Name: r.Name, Zone: path.Base(r.Zone), ID: r.ID, Status: r.Status,
			ScratchName: name, Owner: r.Labels[lifecycle.LabelOwner],
		},
		Project:     project,
		MachineType: path.Base(r.MachineType),
		Generation:  r.Labels[lifecycle.LabelGeneration],
	}
	for _, d := range r.Disks {
		if d.Boot {
			remote.BootDisk = d.Source
		}
	}
	readAccessMetadata(&remote, r.Metadata.Items)
	return remote, nil
}

// readAccessMetadata copies the login settings attach needs.
func readAccessMetadata(remote *lifecycle.Remote, items []metadataItem) {
	for _, item := range items {
		switch item.Key {
		case "enable-oslogin":
			remote.OSLogin = strings.EqualFold(item.Value, "true")
		case "ssh-keys":
			for _, line := range strings.Split(item.Value, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					remote.SSHKeys = append(remote.SSHKeys, line)
				}
			}
		}
	}
}

// OSLoginKeys implements lifecycle.Cloud.
func (c *Cloud) OSLoginKeys(ctx context.Context, project string) ([]string, error) {
	out, err := c.Runner.Run(ctx, run.Command{Name: c.Gcloud, Args: []string{"compute", "os-login", "describe-profile", "--project", project, "--format=json"}, Quiet: true})
	if err != nil {
		return nil, fmt.Errorf("reading the OS Login profile: %w", err)
	}
	var profile struct {
		SSHPublicKeys map[string]struct {
			Key string `json:"key"`
		} `json:"sshPublicKeys"`
	}
	if err := json.Unmarshal(out, &profile); err != nil {
		return nil, fmt.Errorf("decoding the OS Login profile: %w", err)
	}
	var keys []string
	for _, k := range profile.SSHPublicKeys {
		keys = append(keys, k.Key)
	}
	return keys, nil
}

const (
	varsFile = "scratch.tfvars.json"
	planFile = "scratch.tfplan"
)

// prepare writes the embedded configuration and the variables, then inits.
func (c *Cloud) prepare(ctx context.Context, dir string, files fs.FS, sub string, vars any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tfs, err := fs.Glob(files, sub+"/*.tf")
	if err != nil {
		return fmt.Errorf("listing embedded configuration: %w", err)
	}
	for _, name := range tfs {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("reading embedded %s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, path.Base(name)), data, 0o600); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
	}
	if err := c.writeVars(dir, vars); err != nil {
		return err
	}
	return c.init(ctx, dir)
}

func (c *Cloud) writeVars(dir string, vars any) error {
	data, err := json.MarshalIndent(vars, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding variables: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, varsFile), data, 0o600); err != nil {
		return fmt.Errorf("writing variables: %w", err)
	}
	return nil
}

func (c *Cloud) init(ctx context.Context, dir string) error {
	_, err := c.tofu(ctx, dir, false, "init", "-upgrade=false")
	return err
}

// planDeletes reports whether the saved plan deletes any resource.
func (c *Cloud) planDeletes(ctx context.Context, dir string) (bool, error) {
	out, err := c.tofu(ctx, dir, true, "show", "-json", planFile)
	if err != nil {
		return false, err
	}
	var plan struct {
		ResourceChanges []struct {
			Change struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(out, &plan); err != nil {
		return false, fmt.Errorf("decoding the plan: %w", err)
	}
	for _, rc := range plan.ResourceChanges {
		for _, a := range rc.Change.Actions {
			if a == "delete" {
				return true, nil
			}
		}
	}
	return false, nil
}

func (c *Cloud) output(ctx context.Context, dir, name string, v any) error {
	out, err := c.tofu(ctx, dir, true, "output", "-json", name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("decoding output %s: %w", name, err)
	}
	return nil
}

func (c *Cloud) tofu(ctx context.Context, dir string, quiet bool, args ...string) ([]byte, error) {
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return nil, err
	}
	return c.Runner.Run(ctx, run.Command{
		Name:  c.Tofu,
		Args:  tofuArgs(args),
		Dir:   dir,
		Quiet: quiet,
		Env: []string{
			"GOOGLE_OAUTH_ACCESS_TOKEN=" + token,
			"TF_IN_AUTOMATION=1",
			"TF_CLI_ARGS=",
		},
	})
}

// tofuArgs adds the noninteractive flags each subcommand accepts.
func tofuArgs(args []string) []string {
	flags := []string{"-no-color"}
	switch args[0] {
	case "init", "plan", "apply", "destroy":
		flags = append(flags, "-input=false")
	}
	return append(append(args[:1:1], flags...), args[1:]...)
}
