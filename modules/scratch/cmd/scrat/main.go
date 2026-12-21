// Command scrat creates and removes disposable development VMs on Google
// Cloud (GCP). Each VM gets Nix and a Home Manager profile and is added to
// the Rex terminal app as a remote host.
//
// Usage:
//
//	scrat up NAME      create NAME, or continue setting it up until it is ready
//	scrat down NAME    delete NAME and everything that belongs to it
//	scrat list         show local records next to the VMs found in the project
//	scrat auth NAME    give NAME the GitHub token and agent API keys from this Mac
//	scrat attach NAME  get SSH and Rex access to NAME, created on another Mac
//	scrat detach NAME  remove that access again
//
// The user guide is docs/scratch-vms.md in the repository.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/access"
	"github.com/thebromo/nixos-config/scratch/internal/gcp"
	"github.com/thebromo/nixos-config/scratch/internal/guest"
	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/onepassword"
	"github.com/thebromo/nixos-config/scratch/internal/rexhost"
	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/secret"
	"github.com/thebromo/nixos-config/scratch/internal/source"
	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// tofuPath is the OpenTofu binary. The Nix package sets it at link time to
// an OpenTofu build that already contains the Google provider.
var tofuPath = "tofu"

// command is one subcommand: its name, the argument summary and one line of
// help for the usage text, and the function that runs it.
type command struct {
	name    string
	args    string
	summary string
	run     func(ctx context.Context, env *environment, args []string) error
}

var commands = []command{
	{"up", "NAME [flags]", "create NAME or resume it until it is ready", cmdUp},
	{"down", "NAME", "delete NAME, its disk and its local access", cmdDown},
	{"list", "[--json]", "list scratch VMs", cmdList},
	{"auth", "NAME [flags]", "give NAME a fresh GitHub token and agent API keys from this Mac", cmdAuth},
	{"attach", "NAME [flags]", "use NAME, created on another Mac, from this one (key from 1Password)", cmdAttach},
	{"detach", "NAME", "remove this Mac's access to an attached NAME; the VM stays", cmdDetach},
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: scrat COMMAND ...") //nolint:errcheck // usage output
	for _, c := range commands {
		fmt.Fprintf(w, "  scrat %-6s %-13s %s\n", c.name, c.args, c.summary) //nolint:errcheck // usage output
	}
}

// exitUsage is the exit status for a command line that could not be parsed.
const exitUsage = 2

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(exitUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for _, c := range commands {
		if c.name != os.Args[1] {
			continue
		}
		env, err := newEnvironment()
		if err == nil {
			err = c.run(ctx, env, os.Args[2:])
		}
		if errors.Is(err, errUsage) {
			os.Exit(exitUsage)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "scrat:", err) //nolint:errcheck // final error
			os.Exit(1)
		}
		return
	}
	if os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		usage(os.Stdout)
		return
	}
	usage(os.Stderr)
	os.Exit(exitUsage)
}

// errUsage tells main that the usage text was already printed, so it only
// has to exit with exitUsage.
var errUsage = errors.New("usage")

// environment holds everything scrat reads from this machine: environment
// variables, the home directory and tool paths. It is read once at start.
type environment struct {
	home     string
	store    state.Store
	defaults lifecycle.Defaults
	gcloud   string
	// repo is the nixos-config checkout deployed to the guests.
	repo string
	// vault is the 1Password vault for new SSH keys. When it is empty, new
	// keys are kept as files in the state directory instead.
	vault string
	// agent is the path of the 1Password SSH agent socket.
	agent string
}

func newEnvironment() (*environment, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := os.Getenv("SCRATCH_STATE_DIR")
	if root == "" {
		base := os.Getenv("XDG_STATE_HOME")
		if base == "" {
			base = filepath.Join(home, ".local", "state")
		}
		root = filepath.Join(base, "scratch")
	}
	gcloud, err := exec.LookPath("gcloud")
	if err != nil {
		return nil, fmt.Errorf("gcloud is not on PATH: %w", err)
	}
	if gcloud, err = filepath.Abs(gcloud); err != nil {
		return nil, err
	}
	return &environment{
		vault:  os.Getenv(vaultVar),
		agent:  envOr("SCRATCH_SSH_AGENT", defaultAgent(home)),
		repo:   findRepo(home),
		home:   home,
		store:  state.Store{Root: root},
		gcloud: gcloud,
		defaults: lifecycle.Defaults{
			Project:      envOr("SCRATCH_PROJECT", "chipmind-staging"),
			Zone:         envOr("SCRATCH_ZONE", "europe-west6-b"),
			MachineType:  envOr("SCRATCH_MACHINE_TYPE", "e2-standard-8"),
			DiskSizeGB:   80,
			DiskType:     "pd-balanced",
			ImageProject: "ubuntu-os-cloud",
			ImageFamily:  "ubuntu-2404-lts-amd64",
			User:         envOr("SCRATCH_USER", "manuel"),
		},
	}, nil
}

// vaultVar is the environment variable that names the 1Password vault for
// the VMs' SSH keys.
const vaultVar = "SCRATCH_SSH_VAULT"

// defaultAgent returns where the 1Password app puts its SSH agent socket.
func defaultAgent(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Group Containers", "2BUA8C4S2C.com.1password", "t", "agent.sock")
	}
	return filepath.Join(home, ".1password", "agent.sock")
}

// findRepo returns the nixos-config checkout to deploy. It uses $SCRATCH_REPO
// if set, then the checkout that contains the working directory, and
// finally ~/Development/nixos-config.
func findRepo(home string) string {
	if repo := os.Getenv("SCRATCH_REPO"); repo != "" {
		return repo
	}
	if dir, err := os.Getwd(); err == nil {
		for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "modules", "hosts", "scratch", "default.nix")); err == nil {
				return dir
			}
		}
	}
	return filepath.Join(home, "Development", "nixos-config")
}

// envOr returns the environment variable key, or fallback if it is unset or
// empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// realClock gives the lifecycle service the current time in UTC and a
// Sleep that stops early when the context is cancelled.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now().UTC() }

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// newGeneration returns a random 16-character hex string. It becomes the
// generation label that marks one particular VM, so a recreated VM with the
// same name can be told apart from the old one.
func newGeneration() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// operation is one run of a subcommand, with its own log file and the
// lifecycle service wired to the real tools.
type operation struct {
	svc      *lifecycle.Service
	runner   run.Runner
	logPath  string
	closeLog func()
}

// open starts an operation named op on the VM name. It creates the log file
// under the state directory, removes logs older than logRetention, finds the
// tools it needs on PATH and builds the lifecycle service.
func (env *environment) open(name, op string) (*operation, error) {
	logDir := filepath.Join(env.store.Root, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, err
	}
	pruneLogs(logDir, logRetention)
	logPath := filepath.Join(logDir, fmt.Sprintf("%s-%s-%s.log", name, time.Now().UTC().Format("20060102T150405Z"), op))
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	runner := run.Exec{Log: logFile}
	tokens := &gcp.Tokens{Runner: runner, Gcloud: env.gcloud}
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return nil, err
	}
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return nil, err
	}
	acc := &access.Local{
		Runner: runner, Store: env.store, Home: env.home, Gcloud: env.gcloud,
		SSH: sshBin, SSHKeygen: keygen,
		// Not os.TempDir(): on macOS that path is so long that SSH control
		// socket paths under it go over the operating system's length limit.
		ControlDir: filepath.Join("/tmp", "scratch-"+strconv.Itoa(os.Getuid())),
		Vault:      env.vault, Agent: env.agent,
	}
	// The op CLI is optional. Keys already stored in 1Password keep working
	// through the SSH agent without it. Only creating, attaching and deleting
	// keys need op.
	if opBin, err := exec.LookPath("op"); err == nil {
		acc.Keys = onepassword.CLI{Runner: runner, Op: opBin}
	} else if env.vault != "" {
		return nil, fmt.Errorf("%s is set but op is not on PATH: %w", vaultVar, err)
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	// On the Mac, rex is inside the Rex app bundle, and the app puts it on
	// PATH.
	rexBin, err := exec.LookPath("rex")
	if err != nil {
		return nil, fmt.Errorf("rex is not on PATH (install the Rex app): %w", err)
	}
	g := &guest.SSH{Runner: runner, Access: acc}
	svc := &lifecycle.Service{
		Workspace:   g,
		GitHubToken: githubToken(runner),
		Sources:     &source.Git{Runner: runner, Git: gitBin, Repo: env.repo, Warn: os.Stdout},
		Guest:       g,
		Probe:       g,
		Rex:         &rexhost.CLI{Runner: runner, Rex: rexBin, RemoteTimeout: "60s"},
		Store:       env.store,
		Cloud: &gcp.Cloud{
			Runner: runner, Tokens: tokens, Gcloud: env.gcloud, Tofu: tofuPath,
			QuotaProject: env.defaults.Project, Sleep: realClock{}.Sleep,
		},
		Access:         acc,
		Clock:          realClock{},
		Out:            os.Stdout,
		Defaults:       env.defaults,
		NewGeneration:  newGeneration,
		HostKeyTimeout: 4 * time.Minute,
		SSHTimeout:     4 * time.Minute,
		TailnetTimeout: 15 * time.Minute,
		PollInterval:   5 * time.Second,
	}
	if os.Getenv("SCRATCH_AGENT_KEYS_COMMAND") != "" {
		svc.AgentKeys = func(ctx context.Context) ([]byte, error) {
			return runner.Run(ctx, run.Command{Name: "sh", Args: []string{"-c", `eval "$SCRATCH_AGENT_KEYS_COMMAND"`}, Quiet: true})
		}
	}
	return &operation{svc: svc, runner: runner, logPath: logPath, closeLog: func() { logFile.Close() }}, nil //nolint:errcheck,gosec // log file
}

// githubToken returns the source of the GitHub token that `up` and `auth`
// give to the VMs. It runs $SCRATCH_GITHUB_TOKEN_COMMAND if that is set and
// reads the macOS login keychain otherwise. It returns nil when neither is
// available.
func githubToken(runner run.Runner) lifecycle.TokenSource {
	src := secret.GitHub{Runner: runner, Command: os.Getenv(secret.CommandVar)}
	if src.Command == "" {
		security, err := exec.LookPath("security")
		if err != nil {
			return nil
		}
		src.Security = security
	}
	return src.Token
}

// logRetention is how long operation logs are kept.
const logRetention = 30 * 24 * time.Hour

// pruneLogs deletes operation logs older than maxAge. Errors are ignored,
// because an old log left behind does no harm.
func pruneLogs(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name())) //nolint:errcheck // best effort
		}
	}
}

// parse parses args with fs and returns the single NAME argument. Flags may
// come before and after NAME. It prints usage and returns errUsage if NAME is
// missing or given more than once.
func parse(fs *flag.FlagSet, args []string) (string, error) {
	var name string
	for {
		if err := fs.Parse(args); err != nil {
			return "", errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		if name != "" {
			fmt.Fprintln(os.Stderr, "scrat: only one NAME") //nolint:errcheck // usage output
			return "", errUsage
		}
		name, args = fs.Arg(0), fs.Args()[1:]
	}
	if name == "" {
		fs.Usage()
		return "", errUsage
	}
	return name, nil
}

func cmdUp(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	var opts lifecycle.UpOptions
	fs.StringVar(&opts.Spec.Project, "project", "", "GCP project (default "+env.defaults.Project+")")
	fs.StringVar(&opts.Spec.Zone, "zone", "", "zone (default "+env.defaults.Zone+")")
	fs.StringVar(&opts.Spec.MachineType, "machine-type", "", "machine type (default "+env.defaults.MachineType+")")
	fs.IntVar(&opts.Spec.DiskSizeGB, "disk-size", 0, "boot disk size in GB (default "+strconv.Itoa(env.defaults.DiskSizeGB)+")")
	fs.BoolVar(&opts.Replace, "replace", false, "allow deleting and recreating an existing VM")
	fs.BoolVar(&opts.Local, "local", false, "deploy the working tree including uncommitted changes")
	fs.BoolVar(&opts.Update, "update", false, "redeploy the current repository revision to an existing VM")
	fs.BoolVar(&opts.Tailscale, "tailscale", false, "let the VM's Rex server join your tailnet (asks you to sign it in once)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: scrat up NAME [flags]") //nolint:errcheck // usage output
		fs.PrintDefaults()
	}
	name, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, err := env.open(name, "up")
	if err != nil {
		return err
	}
	defer op.closeLog()
	start := time.Now()
	inst, err := op.svc.Up(ctx, name, opts)
	if err != nil {
		return failure(op, name, "up", err)
	}
	fmt.Printf("\n%s is %s after %s\n", name, inst.Phase, time.Since(start).Round(time.Second)) //nolint:errcheck // result
	if inst.Source != nil {
		fmt.Printf("deployed revision: %s\n", inst.Source.ID()) //nolint:errcheck // result
	}
	fmt.Printf("\nOn this Mac:\n  ssh %s\n  rex -S %s new\n"+ //nolint:errcheck // result
		"Rex app: the app does not list hosts added from the command line. Add it once with\n"+
		"  Add Remote Host… → %s\n"+
		"Inside the VM, plain `rex new` uses its own server.\n"+
		"Replace the VM's GitHub token and agent API keys: scrat auth %s\n",
		inst.SSHAlias, inst.SSHAlias, appEndpoint(inst), name)
	if inst.Artifacts.KeyItem != "" {
		fmt.Printf("From another Mac signed in to 1Password vault %s: scrat attach %s\n", inst.Artifacts.KeyVault, name) //nolint:errcheck // result
	}
	return nil
}

func cmdAttach(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	project := fs.String("project", "", "GCP project (default "+env.defaults.Project+")")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: scrat attach NAME [flags]\n\n"+ //nolint:errcheck // usage output
			"Finds NAME in the project, takes its SSH key from 1Password vault $%s,\n"+
			"pins its host keys and adds the SSH alias and Rex host on this Mac.\n"+
			"The VM is not changed; the Mac that created it keeps managing it.\n\n", vaultVar)
		fs.PrintDefaults()
	}
	name, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, err := env.open(name, "attach")
	if err != nil {
		return err
	}
	defer op.closeLog()
	start := time.Now()
	inst, err := op.svc.Attach(ctx, name, *project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nscrat attach %s failed: %v\n  log: %s\n", name, err, op.logPath) //nolint:errcheck // report
		return errors.New("failed")
	}
	fmt.Printf("\n%s is attached after %s\n\n  ssh %s\n  rex -S %s new\n"+ //nolint:errcheck // result
		"Rex app: Add Remote Host… → %s\n"+
		"Remove this Mac's access: scrat detach %s\n",
		name, time.Since(start).Round(time.Second), inst.SSHAlias, inst.SSHAlias, appEndpoint(inst), name)
	return nil
}

// appEndpoint is the address to give the Rex app for inst: the tailnet
// address if the VM has one, because it also works from devices without the
// SSH alias, such as a phone. Otherwise it is the SSH alias.
func appEndpoint(inst state.Instance) string {
	if inst.Artifacts.TailnetURL != "" {
		return inst.Artifacts.TailnetURL
	}
	return "ssh://" + inst.SSHAlias
}

func cmdDetach(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("detach", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(fs.Output(), "usage: scrat detach NAME") } //nolint:errcheck // usage output
	name, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, err := env.open(name, "detach")
	if err != nil {
		return err
	}
	defer op.closeLog()
	res, err := op.svc.Detach(ctx, name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nscrat detach %s failed: %v\n  log: %s\n", name, err, op.logPath) //nolint:errcheck // report
		return errors.New("failed")
	}
	if !res.Found {
		fmt.Printf("%s: not attached here\n", name) //nolint:errcheck // result
		return nil
	}
	fmt.Printf("%s detached; the VM keeps running\n", name) //nolint:errcheck // result
	return nil
}

func cmdDown(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("down", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(fs.Output(), "usage: scrat down NAME") } //nolint:errcheck // usage output
	name, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, err := env.open(name, "down")
	if err != nil {
		return err
	}
	defer op.closeLog()
	start := time.Now()
	res, err := op.svc.Down(ctx, name)
	if err != nil {
		return failure(op, name, "down", err)
	}
	if !res.Found {
		fmt.Printf("%s: nothing to remove\n", name) //nolint:errcheck // result
		return nil
	}
	fmt.Printf("\n%s removed after %s\n", name, time.Since(start).Round(time.Second)) //nolint:errcheck // result
	return nil
}

func cmdAuth(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("auth", flag.ContinueOnError)
	hostname := fs.String("hostname", "github.com", "GitHub host")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: scrat auth NAME [flags]\n\n"+ //nolint:errcheck // usage output
			"Reads the token from $SCRATCH_GITHUB_TOKEN_COMMAND (its stdout), else from the\n"+
			"keychain item %q with the host as account:\n"+
			"  security add-generic-password -U -s %s -a github.com -w\n"+
			"For github.com it also sends the API keys for claude_api and codex_api that\n"+
			"$SCRATCH_AGENT_KEYS_COMMAND prints, if that is set.\n\n",
			secret.KeychainService, secret.KeychainService)
		fs.PrintDefaults()
	}
	name, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, err := env.open(name, "auth")
	if err != nil {
		return err
	}
	defer op.closeLog()
	if op.svc.GitHubToken == nil {
		return fmt.Errorf("no keychain (security is not on PATH); set %s", secret.CommandVar)
	}
	if err := op.svc.AuthGitHub(ctx, name, *hostname); err != nil {
		fmt.Fprintf(os.Stderr, "\nscrat auth %s failed: %v\n  log: %s\n", name, err, op.logPath) //nolint:errcheck // report
		return errors.New("failed")
	}
	fmt.Printf("\ngh and git on %s use the token for %s\n", name, *hostname) //nolint:errcheck // result
	return nil
}

// failure prints why the subcommand verb failed on name, where its log is
// and what to run next. It returns a short error, because the details are
// already printed.
func failure(op *operation, name, verb string, err error) error {
	fmt.Fprintf(os.Stderr, "\nscrat %s %s failed: %v\n  log: %s\n", verb, name, err, op.logPath) //nolint:errcheck // report
	switch {
	case errors.Is(err, state.ErrBusy):
	case errors.Is(err, lifecycle.ErrLocalCleanup):
		fmt.Fprintf(os.Stderr, "  the VM and its disk are deleted; retry the local cleanup: scrat down %s\n", name) //nolint:errcheck // report
	case verb == "up":
		fmt.Fprintf(os.Stderr, "  resume: scrat up %s\n  remove: scrat down %s\n", name, name) //nolint:errcheck // report
	default:
		fmt.Fprintf(os.Stderr, "  the state and SSH access are kept; retry: scrat down %s\n", name) //nolint:errcheck // report
	}
	return errors.New("failed")
}

func cmdList(ctx context.Context, env *environment, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	op, err := env.open("list", "list")
	if err != nil {
		return err
	}
	defer op.closeLog()
	rows, listErr := op.svc.List(ctx)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rows); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tPHASE\tCLOUD\tZONE\tINSTANCE\tNOTE") //nolint:errcheck // table
		for _, r := range rows {
			note := r.LastError
			if r.Attached && note == "" {
				note = "attached (created on another Mac)"
			}
			if r.Untracked {
				note = "no local record (owner " + r.Owner + ")"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Phase, r.Cloud, r.Zone, r.Instance, truncate(note, 60)) //nolint:errcheck // table
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if listErr != nil {
		return fmt.Errorf("querying the cloud (local records shown): %w", listErr)
	}
	return nil
}

// truncate shortens s if it is longer than n bytes. It keeps the first n-1
// bytes and adds an ellipsis.
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n-1] + "…"
	}
	return s
}
