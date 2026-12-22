package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const tailnetURL = "https://nixscratch-exp.example.ts.net"

// signIn makes the Rex server of the VM "exp" wait for a sign-in first, then
// join the tailnet.
func signIn(f fixture) {
	f.rex.tailnets["scratch-exp"] = []Tailnet{
		{State: "starting"},
		{State: TailnetNeedsLogin, AuthURL: "https://login.tailscale.com/a/123"},
		{State: TailnetNeedsLogin, AuthURL: "https://login.tailscale.com/a/123"},
		{State: TailnetRunning, URL: tailnetURL},
	}
}

func TestUpWithTailscaleShowsTheSignInLinkAndUsesTheTailnetFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var out bytes.Buffer
	f.svc.Out = &out
	signIn(f)

	inst, err := f.svc.Up(context.Background(), "exp", UpOptions{Tailscale: true})
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Tailscale || inst.Artifacts.TailnetURL != tailnetURL {
		t.Fatalf("tailscale %v, url %q", inst.Tailscale, inst.Artifacts.TailnetURL)
	}
	if n := strings.Count(out.String(), "https://login.tailscale.com/a/123"); n != 1 {
		t.Fatalf("sign-in link shown %d times:\n%s", n, out.String())
	}
	want := []string{tailnetURL, "ssh://scratch-exp"}
	if len(f.rex.hosts) != 1 || !slices.Equal(f.rex.hosts[0].Endpoints, want) {
		t.Fatalf("hosts %+v, want endpoints %v", f.rex.hosts, want)
	}
}

func TestTailscaleCanBeTurnedOnForAnExistingVM(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	ran := len(f.guest.ran)
	f.sources.head = "rev2"
	signIn(f)

	inst, err := f.svc.Up(ctx, "exp", UpOptions{Tailscale: true})
	if err != nil {
		t.Fatal(err)
	}
	// The current revision is deployed, because the old snapshot's profile
	// may not know the Tailscale setting.
	again := strings.Join(f.guest.ran[ran:], " ")
	if !strings.Contains(again, ":activate@rev2") || strings.Contains(again, ":nix") {
		t.Fatalf("steps run again: %s", again)
	}
	if !slices.Equal(f.rex.hosts[0].Endpoints, []string{tailnetURL, "ssh://scratch-exp"}) || inst.Artifacts.RexHostID != f.rex.hosts[0].ID {
		t.Fatalf("hosts %+v", f.rex.hosts)
	}
}

func TestUpFailsWhenTheServerRunsWithoutTailscale(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.svc.Up(context.Background(), "exp", UpOptions{Tailscale: true}); !errors.Is(err, ErrTailscaleOff) {
		t.Fatalf("got %v", err)
	}
}

func TestDownSignsTheVMOutOfTheTailnet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	signIn(f)
	if _, err := f.svc.Up(ctx, "exp", UpOptions{Tailscale: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.rex.left, []string{"ssh://scratch-exp"}) || len(f.rex.hosts) != 0 {
		t.Fatalf("left %v, hosts %+v", f.rex.left, f.rex.hosts)
	}
}

func TestAttachUsesTheTailnetOfTheVM(t *testing.T) {
	t.Parallel()
	creator, other := newFixture(t), newFixture(t)
	other.svc.Cloud, other.cloud = creator.cloud, creator.cloud
	other.access.vault = []string{"ssh-ed25519 KEY"}
	ctx := context.Background()
	signIn(creator)
	if _, err := creator.svc.Up(ctx, "exp", UpOptions{Tailscale: true}); err != nil {
		t.Fatal(err)
	}
	other.rex.tailnets["scratch-exp"] = []Tailnet{{State: TailnetRunning, URL: tailnetURL}}

	inst, err := other.svc.Attach(ctx, "exp", "")
	if err != nil {
		t.Fatal(err)
	}
	if inst.Artifacts.TailnetURL != tailnetURL || !slices.Equal(other.rex.hosts[0].Endpoints, []string{tailnetURL, "ssh://scratch-exp"}) {
		t.Fatalf("url %q, hosts %+v", inst.Artifacts.TailnetURL, other.rex.hosts)
	}
}
