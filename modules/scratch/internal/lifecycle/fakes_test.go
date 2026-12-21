package lifecycle

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// fakeCloud is an in-memory project with one zone.
type fakeCloud struct {
	vms        map[string]fakeVM // by instance name
	nextID     int
	applies    int
	destroyErr error
	applyErr   error
	osLogin    bool
	hostKeys   []string
	// liveSubnets is the shared network as another machine left it.
	liveSubnets map[string]string
	// byDir is what each OpenTofu directory's state owns.
	byDir map[string]string
}

type fakeVM struct {
	id     string
	labels map[string]string
	disk   bool
	// sshKeys is the ssh-keys metadata.
	sshKeys []string
}

func newFakeCloud() *fakeCloud {
	return &fakeCloud{vms: map[string]fakeVM{}, byDir: map[string]string{}, nextID: 1000, hostKeys: []string{"ssh-ed25519 AAAA"}}
}

func (c *fakeCloud) CheckAccess(context.Context, string) (Policy, error) {
	return Policy{Operator: "op@example.com", OSLoginEnforced: c.osLogin}, nil
}

func (c *fakeCloud) OSLoginAccount(context.Context, string) (state.Account, error) {
	return state.Account{Mode: state.AccountOSLogin, User: "op_example_com", Home: "/home/op_example_com"}, nil
}

func (c *fakeCloud) PrepareCreate(_ context.Context, spec *state.Spec, _ Defaults) error {
	spec.Image = "image-1"
	return nil
}

func (c *fakeCloud) LiveSubnets(context.Context, string, string) (map[string]string, error) {
	out := map[string]string{}
	for r, cidr := range c.liveSubnets {
		out[r] = cidr
	}
	return out, nil
}

func (c *fakeCloud) ApplyFoundation(_ context.Context, _ string, f state.Foundation) (map[string]string, error) {
	out := map[string]string{}
	for r := range f.Subnets {
		out[r] = "subnet-" + r
	}
	return out, nil
}

func (c *fakeCloud) ApplyInstance(_ context.Context, dir string, in InstanceInput, _ bool) (ApplyResult, error) {
	c.applies++
	if c.applyErr != nil {
		return ApplyResult{}, c.applyErr
	}
	name := in.Instance.InstanceName
	c.byDir[dir] = name
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ApplyResult{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte("{}"), 0o600); err != nil {
		return ApplyResult{}, err
	}
	vm, ok := c.vms[name]
	if !ok {
		c.nextID++
		vm = fakeVM{id: itoa(c.nextID), disk: true}
	}
	vm.labels = in.Labels
	vm.sshKeys = []string{in.Instance.Account.User + ":" + in.PublicKey}
	c.vms[name] = vm
	return ApplyResult{InstanceID: vm.id, BootDisk: "disks/" + name}, nil
}

func (c *fakeCloud) Observe(_ context.Context, inst state.Instance) (Observation, error) {
	vm, ok := c.vms[inst.InstanceName]
	if !ok {
		return Observation{}, nil
	}
	return Observation{Exists: true, ID: vm.id, Status: "RUNNING", Generation: vm.labels[LabelGeneration], DiskExists: vm.disk}, nil
}

func (c *fakeCloud) HostKeys(context.Context, state.Instance) ([]string, error) {
	return c.hostKeys, nil
}

func (c *fakeCloud) DestroyInstance(_ context.Context, dir string) error {
	if c.destroyErr != nil {
		return c.destroyErr
	}
	delete(c.vms, c.byDir[dir])
	return nil
}

func (c *fakeCloud) ListOwned(context.Context, string) ([]OwnedVM, error) {
	var out []OwnedVM
	for name, vm := range c.vms {
		out = append(out, OwnedVM{Name: name, ID: vm.id, Status: "RUNNING", ScratchName: vm.labels[LabelName]})
	}
	return out, nil
}

func (c *fakeCloud) Describe(_ context.Context, project, name string) (RemoteVM, error) {
	vm, ok := c.vms[InstancePrefix+name]
	if !ok || vm.labels[LabelName] != name {
		return RemoteVM{}, ErrVMNotFound
	}
	return RemoteVM{
		OwnedVM: OwnedVM{Name: InstancePrefix + name, Zone: "europe-west6-b", ID: vm.id, Status: "RUNNING", ScratchName: name, Owner: vm.labels[LabelOwner]},
		Project: project, MachineType: "e2-standard-4", Generation: vm.labels[LabelGeneration],
		BootDisk: "disks/" + InstancePrefix + name, SSHKeys: vm.sshKeys,
	}, nil
}

func (c *fakeCloud) OSLoginKeys(context.Context, string) ([]string, error) { return nil, nil }

func itoa(n int) string { return strconv.Itoa(n) }

type fakeAccess struct {
	configured map[string]bool
	removeErr  error
	reachable  bool
	// vault holds the public keys in the shared key store. deleted lists
	// the keys that Remove deleted from it.
	vault   []string
	deleted []string
}

func (a *fakeAccess) EnsureKey(_ context.Context, inst *state.Instance) (string, error) {
	inst.Artifacts.IdentityFile = "/keys/" + inst.Name
	return "ssh-ed25519 KEY", nil
}

func (a *fakeAccess) AttachKey(_ context.Context, inst *state.Instance, authorized []string) error {
	for _, k := range a.vault {
		for _, want := range authorized {
			if k == want {
				inst.Artifacts.IdentityFile = "/keys/" + inst.Name + ".pub"
				inst.Artifacts.KeyItem = k
				return nil
			}
		}
	}
	return ErrKeyNotShared
}

func (a *fakeAccess) Authorize(context.Context, *state.Instance, string) error { return nil }

func (a *fakeAccess) Configure(_ context.Context, inst *state.Instance, _ []string) error {
	a.configured[inst.Name] = true
	inst.Artifacts.SSHConfig = "/ssh/" + inst.Name
	return nil
}

func (a *fakeAccess) Reachable(context.Context, state.Instance) error {
	if !a.reachable {
		return errors.New("connection refused")
	}
	return nil
}

func (a *fakeAccess) Remove(_ context.Context, inst *state.Instance) error {
	if a.removeErr != nil {
		return a.removeErr
	}
	delete(a.configured, inst.Name)
	if inst.Artifacts.KeyItem != "" && !inst.Attached {
		a.deleted = append(a.deleted, inst.Artifacts.KeyItem)
	}
	inst.Artifacts = state.Artifacts{}
	return nil
}

// fakeClock moves forward only when Sleep is called, so tests never wait.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

type fixture struct {
	svc     *Service
	cloud   *fakeCloud
	access  *fakeAccess
	sources *fakeSources
	guest   *fakeGuest
	rex     *fakeRex
	ws      *fakeWorkspace
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	cloud := newFakeCloud()
	acc := &fakeAccess{configured: map[string]bool{}, reachable: true}
	gen := 0
	sources := &fakeSources{head: "rev1"}
	g := &fakeGuest{}
	rex := &fakeRex{probes: map[string]string{}, tailnets: map[string][]Tailnet{}}
	ws := &fakeWorkspace{}
	svc := &Service{
		Workspace: ws,
		Rex:       rex,
		Probe:     rex,
		Sources:   sources,
		Guest:     g,
		Store:     state.Store{Root: t.TempDir()},
		Cloud:     cloud,
		Access:    acc,
		Clock:     &fakeClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)},
		Out:       io.Discard,
		Defaults: Defaults{
			Project: "proj", Zone: "europe-west6-b", MachineType: "e2-standard-4",
			DiskSizeGB: 80, DiskType: "pd-balanced", User: "manuel",
		},
		NewGeneration:  func() string { gen++; return "gen" + itoa(gen) },
		HostKeyTimeout: time.Minute,
		SSHTimeout:     time.Minute,
		TailnetTimeout: 10 * time.Minute,
		PollInterval:   5 * time.Second,
	}
	return fixture{svc: svc, cloud: cloud, access: acc, sources: sources, guest: g, rex: rex, ws: ws}
}

func (f fixture) load(t *testing.T, name string) (state.Instance, bool) {
	t.Helper()
	inst, ok, err := f.svc.Store.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	return inst, ok
}

type fakeSources struct {
	head     string
	captures int
}

func (f *fakeSources) Capture(_ context.Context, dest string, local bool) (Snapshot, error) {
	f.captures++
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return Snapshot{}, err
	}
	if err := os.WriteFile(dest, []byte(f.head), 0o600); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Source: state.Source{Revision: f.head, Dirty: local, Digest: "d-" + f.head}, Archive: dest}, nil
}

func (f *fakeSources) Head(context.Context) (string, error) { return f.head, nil }

// fakeGuest records the steps it ran per VM and can fail one step once.
type fakeGuest struct {
	ran    []string
	failAt Step
}

func (g *fakeGuest) Run(_ context.Context, inst state.Instance, step Step, snap Snapshot) error {
	if step == g.failAt {
		g.failAt = ""
		return errors.New("interrupted")
	}
	g.ran = append(g.ran, inst.InstanceID+":"+step.key(snap.Source))
	return nil
}

// fakeRex is a host list plus guests that run probe commands.
type fakeRex struct {
	hosts     []RexHost
	nextID    int
	removeErr error
	runErr    error
	// probes maps an SSH alias to the nonce its last command wrote.
	probes map[string]string
	// tailnets maps an SSH alias to the answers its Rex server gives about
	// Tailscale, one per call. The last answer repeats. Without answers the
	// server runs without Tailscale.
	tailnets map[string][]Tailnet
	// left lists the servers signed out of Tailscale.
	left []string
}

// alias returns the SSH alias of the VM that server reaches: an ssh://
// endpoint or a tailnet address that one of the VMs reported.
func (r *fakeRex) alias(server string) string {
	if a, ok := strings.CutPrefix(server, "ssh://"); ok {
		return a
	}
	for a, answers := range r.tailnets {
		for _, t := range answers {
			if t.URL == server {
				return a
			}
		}
	}
	return server
}

func (r *fakeRex) Tailnet(_ context.Context, server string) (Tailnet, error) {
	a := r.alias(server)
	answers := r.tailnets[a]
	if len(answers) == 0 {
		return Tailnet{State: TailnetDisabled}, nil
	}
	if len(answers) > 1 {
		r.tailnets[a] = answers[1:]
	}
	return answers[0], nil
}

func (r *fakeRex) LeaveTailnet(_ context.Context, server string) error {
	r.left = append(r.left, server)
	return nil
}

func (r *fakeRex) Hosts(context.Context) ([]RexHost, error) {
	return append([]RexHost(nil), r.hosts...), nil
}

func (r *fakeRex) Add(_ context.Context, label string, endpoints []string) error {
	r.nextID++
	r.hosts = append(r.hosts, RexHost{ID: "host:" + strconv.Itoa(r.nextID), Label: label, Endpoints: endpoints})
	return nil
}

func (r *fakeRex) SetEndpoints(_ context.Context, label string, endpoints []string) error {
	for i := range r.hosts {
		if r.hosts[i].Label == label {
			r.hosts[i].Endpoints = endpoints
		}
	}
	return nil
}

func (r *fakeRex) Remove(_ context.Context, label string) error {
	if r.removeErr != nil {
		return r.removeErr
	}
	kept := r.hosts[:0]
	for _, h := range r.hosts {
		if h.Label != label {
			kept = append(kept, h)
		}
	}
	r.hosts = kept
	return nil
}

func (r *fakeRex) StartProbe(_ context.Context, server, command string) error {
	if r.runErr != nil {
		return r.runErr
	}
	// The command is `... printf %s NONCE > ...`.
	fields := strings.Fields(command)
	for i, f := range fields {
		if f == "%s" && i+1 < len(fields) {
			r.probes[r.alias(server)] = fields[i+1]
		}
	}
	return nil
}

func (r *fakeRex) EndProbe(context.Context, string) {}

func (r *fakeRex) ReadProbe(_ context.Context, inst state.Instance) (string, error) {
	return r.probes[inst.SSHAlias], nil
}

// fakeWorkspace records the logins and clone runs it received. While
// cloneErr is set, every clone fails with it.
type fakeWorkspace struct {
	logins   []string
	keys     int
	clones   int
	cloneErr error
}

func (w *fakeWorkspace) LoginGitHub(_ context.Context, inst state.Instance, hostname, token string) error {
	w.logins = append(w.logins, inst.Name+"@"+hostname+"="+token)
	return nil
}

func (w *fakeWorkspace) StoreAgentKeys(context.Context, state.Instance, []byte) error {
	w.keys++
	return nil
}

func (w *fakeWorkspace) CloneRepos(context.Context, state.Instance) error {
	w.clones++
	return w.cloneErr
}
