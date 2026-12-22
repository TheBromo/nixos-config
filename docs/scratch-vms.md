# Scratch VMs

Disposable, terminal-only development VMs in GCP, configured with this
repository's headless Home Manager profile.

```sh
scrat up experiment             # create, or resume/reconcile, "experiment"
scrat up experiment --tailscale # the same, and put its Rex server on your tailnet
rex -S scratch-experiment new   # from the Mac: a session on the VM
rex new                         # inside the VM (after ssh): its own Rex server
ssh scratch-experiment          # SSH alias through IAP
scrat list                      # local records next to the labeled VMs in the project
scrat auth experiment           # give gh and git on the VM a GitHub token from this Mac
scrat down experiment           # delete the VM, its boot disk and local access
scrat attach experiment         # on another Mac: SSH and Rex access to the same VM
scrat detach experiment         # remove that Mac's access; the VM stays
```

`scrat` is installed by `homeModules.scrat` (on `manuel-darwin`) and is
also available as `nix run .#scrat`. Only the command is called `scrat`; the
names it creates keep `scratch` (VMs `nixscratch-NAME`, SSH aliases and Rex
hosts `scratch-NAME`, labels, `~/.local/state/scratch`, `SCRATCH_*`
variables), so existing VMs and state keep working.

## What `up` does

1. Checks gcloud credentials, the IAM permissions it needs, the effective
   `compute.requireOsLogin` policy and the regional CPU quota. Nothing is
   created before these pass.
2. Picks the guest account: `manuel` with a public key in instance metadata, or
   the operator's OS Login POSIX account if OS Login is enforced.
3. Applies the shared scratch network (first use only, then a no-op): VPC
   `nixscratch`, one subnet per region and a firewall admitting TCP 22 only from
   IAP's `35.235.240.0/20`.
4. Applies the VM `nixscratch-NAME`: Ubuntu 24.04 LTS, an auto-deleting boot
   disk, an ephemeral external IP for outbound traffic, Shielded VM, **no
   service account**, labels `managed-by=scratch`, `scratch-name`,
   `scratch-generation`, `scratch-owner`.
5. Pins the SSH host keys published by the guest agent (read from the Compute
   API, not trusted on first use), writes `~/.ssh/scratch/NAME.conf` and waits
   for SSH.
6. Bootstraps the guest over SSH, one recorded step at a time:
   - `nix`: the pinned multi-user Nix release (checksum-verified), with flakes
     enabled and `!include nix.custom.conf`;
   - `source`: uploads the source snapshot to
     `~/.local/share/scratch/source/ID`;
   - `caches`: installs the snapshot's `nixCustomConf` root-owned as
     `/etc/nix/nix.custom.conf` (the same caches as `make nix-conf`);
   - `linger`: `loginctl enable-linger` for the account, so its systemd user
     manager, and the Rex server in it, runs without a login and from boot;
   - `docker`: builds `docker` from the snapshot's nixpkgs into the root
     profile `/nix/var/nix/profiles/scratch-docker`, runs its `dockerd` as the
     system service `docker.service` (socket `/var/run/docker.sock`, group
     `docker`) and adds the account to the `docker` group;
   - `activate`: builds `self.lib.scratchHome` for the guest account and
     activates it; Ubuntu's skeleton dotfiles are kept as `*.pre-scratch`;
   - `shell`: makes the profile's zsh the login shell (metadata accounts);
   - `verify`: checks the toolchain as a noninteractive SSH command sees it,
     including that the Docker daemon answers without sudo, and writes
     `~/.local/state/scratch/ready` with the snapshot ID.

7. Sets up the workspace (see [Workspace](#workspace)): hands over the GitHub
   token once, if one is configured, then clones the profile's repositories.
8. Registers the Rex host `scratch-NAME` with the endpoint
   `ssh://scratch-NAME` and proves it works: a command started through Rex on
   the VM writes a random nonce, which is read back over SSH. (`rex hosts
   check` alone is not enough; it succeeds for unreachable hosts.) Only then is
   the VM `ready`.

The guest's Rex comes from the official flake (`inputs.rex`, pinned in
`flake.lock`): `programs.rex` installs the CLI and the SSH TERM fallback,
`services.rex` runs the personal server as the systemd user service `rex`.
Sessions survive client disconnects; after a guest reboot the service starts
again on its own. Rex uses SSH as its only transport; no Rex port is exposed.

### Workspace

`up` hands the VM a GitHub token the first time it runs with one configured
(see [GitHub token](#github-token)); later runs don't ask for it again. Then it
clones the repositories listed in `modules/hosts/scratch/configuration.nix`
(`repos`) that are not on the VM yet:

| Path | Repository |
| --- | --- |
| `~/Development/chipmind` | `https://github.com/chipmind/chipmind` |
| `~/Development/nixos-config` | `https://github.com/thebromo/nixos-config.git` |

The Neovim config is cloned to `~/.config/nvim` by `homeModules.nvimConfig`
during activation. An existing path is never touched, so work on the VM is
safe across `up --update`. A failed clone (for example a private repository
without a token) does not stop `up`; the next `up`, or `scrat auth`, tries
again. Clones use HTTPS through `gh`, so they need the token for private
repositories.

Docker is the root daemon from the repository's pinned nixpkgs, with the CLI,
buildx and compose in the profile. Chipmind mounts `/var/run/docker.sock` into
its containers and starts privileged ones, which rootless Docker could not do
(and Ubuntu's AppArmor blocks the user namespaces it needs for binaries in
the Nix store). Membership in `docker` is root-equivalent on the VM, like the
account's passwordless sudo already is.

The agents' Chrome DevTools browser tool runs the profile's Chromium headless
and without Chromium's sandbox, for the same AppArmor reason. Playwright's own
downloaded browsers need system libraries the VM lacks: in Chipmind,
`make install-python-dependencies INSTALL_PLAYWRIGHT=1` installs them.

Ctrl+F at a shell prompt in the Rex app opens its folder picker
(`modules/home-manager/rex/open-folder.lua`): choose the VM, then a folder in
`~/Development` or a worktree, and the app opens or selects the session for it.
The picker runs on the Mac, so the VM needs nothing installed for it. Switching
to the session needs Remote Control on in the app.

### Rex registration

The Rex host belongs to scratch if it has the recorded ID or one of its
endpoints is `ssh://scratch-NAME`, the alias scratch manages. Every `up`
reconciles it without touching the guest: a host removed in Rex is added
again, edited endpoints are reset. A host with the same label (Rex ignores
case) that matches neither is never edited or removed; `up` stops and says so,
and `down` leaves it alone.

The Rex Mac app does not show hosts added with `rex hosts add` (a known Rex
limitation, deferred upstream): it lists only hosts added in the app, kept in
its own preferences and read at launch. To use a VM from the app, add it once
with **Add Remote Host…** and the address `ssh://scratch-NAME`. scratch
adopts that copy, since it reaches only the alias. `down` removes the host from
the Rex home, but the app keeps its own entry; remove it under Settings →
Remote Hosts.

Host labels sync through the Rex home, so other devices list `scratch-NAME`.
Without Tailscale, only this machine can reach it: the SSH alias, key and IAP
credentials are local.

### Tailscale

With `--tailscale`, the VM's Rex server joins your tailnet as the device
`nixscratch-NAME`. It uses the Tailscale built into Rex, so the VM does not
run tailscaled. SSH through IAP still sets the VM up. Afterwards Rex reaches
the VM directly over the tailnet, from any device on it: both Macs, an iPhone
or an iPad, with no SSH key, gcloud or `scrat attach`.

The first time, `up` prints a Tailscale sign-in link and waits up to 15
minutes until you open it and the device is on the tailnet:

```text
==> open this link to add nixscratch-experiment to your tailnet:

    https://login.tailscale.com/a/...
```

The device then belongs to your Tailscale account, and Rex lets in only that
account. No auth key or other secret is involved. The tailnet needs MagicDNS
and HTTPS certificates turned on (both are in the Tailscale admin console).
If the tailnet requires device approval, `up` says so and waits for it.

The Rex host then has two endpoints, tried in order:
`https://nixscratch-NAME.TAILNET.ts.net` and `ssh://scratch-NAME`. The check
at the end of `up` runs through the tailnet address alone, so a broken tailnet
is not hidden by the SSH fallback. In the Rex app, add the host with the
tailnet address, which `up` prints.

The setting is part of the Home Manager profile that `up` builds on the VM
(`services.rex.tailscale` in `lib.scratchHome`), so it survives reboots and
Rex updates. `scrat up NAME --tailscale` turns it on for an existing VM. Like
`--update`, that deploys the current revision, because the snapshot on the VM
may predate the setting. It also restarts the VM's Rex server, which closes
the terminals open on it. It cannot be turned off again, short of `down` and `up`.
`down` signs the device out of Tailscale before it deletes the VM, which
removes it from the tailnet.

### Source snapshots

By default `up` deploys the committed `HEAD` of the repository (`git archive`,
so exactly that commit and its `flake.lock`), and says so if there are
uncommitted changes. `--local` deploys the working tree instead: tracked and
untracked-but-not-ignored files, at most 64 MiB, symlinks leaving the
repository (`./result`) skipped. `secrets/` and the git-crypt key are excluded
in both modes; the scratch profile never needs them. The snapshot ID is the
commit, plus a content digest for `--local`.

The repository is `$SCRATCH_REPO`, else the checkout containing the current
directory, else `~/Development/nixos-config`.

A bootstrapped VM keeps its snapshot: a later `up` only notes that the
repository has moved on. `up --update` deploys the current snapshot and reruns
the snapshot-specific steps (source, caches, activate, verify). An interrupted
bootstrap resumes at the first unrecorded step with the snapshot it started
with, even if the repository changed in between.

No GitHub or agent credentials are needed: the flake inputs are public, and
Claude/Codex are installed but not logged in.

Running `up` again resumes from the recorded phase. It never creates a
duplicate and never replaces an existing VM: settings are fixed at creation,
conflicting flags are an error, and an OpenTofu plan that would delete the VM
is refused unless `--replace` is given. A VM deleted outside scratch is
recreated (with a new generation label).

Defaults: project `chipmind-staging`, zone `europe-west6-b`, `e2-standard-8`
(8 vCPU, 32 GiB), 80 GB `pd-balanced`. Override per instance with
`--project`, `--zone`, `--machine-type`, `--disk-size`, or the environment
variables `SCRATCH_PROJECT`, `SCRATCH_ZONE`, `SCRATCH_MACHINE_TYPE`,
`SCRATCH_USER`.

## What `down` does

1. Marks the record `destroying`, signs a VM with Tailscale out of the tailnet,
   then runs `tofu destroy` on the instance's own state: exactly the VM this
   record created, never anything matched by name.
2. Confirms through the API that the VM (by immutable ID) and its boot disk are
   gone. Only then is the record marked `cleanup-pending`.
3. Removes the Rex host (only if it belongs to scratch), then the SSH alias,
   pinned host keys, the instance's SSH identity (its 1Password item too) and,
   in OS Login mode, the key on the OS Login profile.
4. Deletes the local record.

If step 1 or 2 fails, everything is kept, including SSH access, and `down` (or
`up`) can be run again. If step 3 fails, the record stays as a tombstone and
the next `down` only retries the local cleanup. `down` of an unknown name
succeeds and does nothing. The shared network is never removed by `down`.

## Local state

```text
~/.local/state/scratch/
  NAME/instance.json      phase, cloud identity, owned artifacts, history
  NAME/tofu/              OpenTofu configuration, variables and state
  NAME/id_ed25519         the instance's own SSH identity (only without 1Password)
  NAME/id_ed25519.pub     its public half
  NAME/known_hosts        host keys pinned from the Compute API
  NAME/source.tar.gz      the snapshot being deployed
  _foundation/            the shared network, same structure
  locks/NAME.lock         one operation per name at a time
  logs/NAME-TIME-OP.log   full output of every command an operation ran
~/.ssh/scratch/NAME.conf  the SSH alias (Include'd from ~/.ssh/config)
```

`up` adds one line at the top of `~/.ssh/config`, `Include ~/.ssh/scratch/*.conf`.
If `~/.ssh/config` is managed by Home Manager (a symlink), add that line there
instead (`programs.ssh.includes`); `up` stops and says so.

The shared network (VPC `nixscratch`, its subnets and the IAP firewall) has its
own state on every machine. When `up` finds it already created by another
machine, it imports it into the local state instead of creating it again: only
a network and firewall carrying scratch's descriptions are adopted, existing
subnet ranges are kept, and a plan that would delete or replace any part of it
is refused.

State is local to the machine that ran `up`. A second machine sees the VMs in
`scrat list` (from labels); with the key in 1Password it can attach to them
(see below), but only the creating machine can `up --update` or `down` them.

### SSH key in 1Password and `scrat attach`

With `SCRATCH_SSH_VAULT` set (on `manuel-darwin`: `Personal`), `up` creates the
VM's SSH key as an SSH Key item `scratch-NAME`, tagged `scratch`, in that
vault. 1Password generates it, so the private half is never on disk; only
`NAME/id_ed25519.pub` is, and the SSH alias names it with `IdentitiesOnly yes`
and sets `IdentityAgent` to the 1Password SSH agent, so ssh asks the agent for
that one key. The first connection after 1Password locks asks for Touch ID;
the Rex app's connections too. An existing VM with a key file gets a 1Password
key on its next `up`: the apply replaces the key in its metadata; the unused
key file goes with the state directory at `down`. `down` deletes the item with the VM.

The 1Password SSH agent must be on (Settings → Developer → "Use the SSH
agent") and serves keys from the Personal/Private vault by default; for
another vault, list it in `~/.config/1Password/ssh/agent.toml`.

On another Mac signed in to the same vault:

```sh
scrat attach experiment   # finds the VM, adopts its key, pins host keys, adds ssh alias + Rex host
ssh scratch-experiment
scrat detach experiment   # removes only that Mac's alias, host keys and Rex host
```

`attach` finds the VM by its scratch labels and instance name in the default
project (`--project` for another), and adopts the `scratch-NAME` item whose
public key is the one the VM actually accepts (its `ssh-keys` metadata, or the
OS Login profile). It reads the cloud but never changes it: no OpenTofu state,
no metadata edits. The attached Mac's record is marked `attached`; `up` and
`down` refuse it, `auth` works, and `detach` removes the local access, also
after the VM is gone. Run `attach` again after the creating Mac recreated the
VM (`--replace`, or it was deleted outside scratch). If the VM's Rex server is
on the tailnet, `attach` puts the tailnet address first in the Rex host, just
like `up`. It never signs a VM in to Tailscale itself.

## Credentials

OpenTofu gets a short-lived token from `gcloud auth print-access-token` through
`GOOGLE_OAUTH_ACCESS_TOKEN` for each run; no application-default credentials
are needed, and the token is never written to state, logs or metadata. Only the
instance's public key goes into instance metadata. The SSH alias sets
`IdentitiesOnly yes` and `ForwardAgent no`, and `IdentityAgent none` (or the
1Password agent, for the VM's own key only), so the operator's other keys and
agent are never offered to the VM. If gcloud's login
has expired, `up` fails before creating anything; run `gcloud auth login`.

### GitHub token

`up` hands the token over once; `scrat auth NAME` hands over a fresh one
(after rotating it) and retries failed clones. Either way `gh` on the VM is
logged in to GitHub. Home Manager already makes `gh` the git credential helper
for github.com, so `git` over HTTPS uses the same token. Without a configured
token nothing is handed over.

Use a fine-grained personal access token for this, not your own `gh` login:
anything on the VM, including the agents, can use it. In GitHub → Settings →
Developer settings → Fine-grained tokens, limit it to the repositories you
work on in VMs, give it an expiry, and grant only what you need (for example
Contents and Pull requests read/write, Metadata read).

On `manuel-darwin` the token comes from 1Password:
`SCRATCH_GITHUB_TOKEN_COMMAND` is set in zsh to
`op read op://Personal/scratch-github/credential`. Save the token as the
credential of an API Credential item `scratch-github` in the `Personal` vault,
and turn on 1Password → Settings → Developer → "Integrate with 1Password CLI".
Each `scrat auth` then asks for Touch ID:

```sh
op read op://Personal/scratch-github/credential >/dev/null && echo ok
scrat auth experiment
```

Any command that prints the token works in `SCRATCH_GITHUB_TOKEN_COMMAND`;
`SCRATCH_GITHUB_HOST` is set for it. Without the variable, `auth` reads the
login keychain item `scratch-github` whose account is the GitHub host, stored
with `security add-generic-password -U -s scratch-github -a github.com -w`
(it prompts for the token, so it never appears in shell history or the
process list).

`--hostname` picks another GitHub host, for example `scrat auth experiment
--hostname github.zhaw.ch`; point the command at that host's token, e.g.
`op read "op://Personal/scratch-$SCRATCH_GITHUB_HOST/credential"`. git's
credential helper covers only github.com, so there only `gh` uses it.

The token travels only on stdin over the SSH alias: never in an argument, the
environment, the operation log, instance metadata, OpenTofu state or a source
snapshot. On the VM it is in `~/.config/gh/hosts.yml` (mode 0600; there is no
keyring), and it disappears with the VM. Run `auth` again to replace it, and
revoke the token in GitHub if a VM may have been compromised. `auth` needs a
bootstrapped VM and takes the instance lock, so it cannot race `down`.

### Agent logins

`claude_api` (Amazon Bedrock) and `codex_api` (Azure OpenAI) use API keys from
1Password. `up` hands them over once, and `scrat auth NAME` replaces them
together with the GitHub token. On `manuel-darwin`,
`SCRATCH_AGENT_KEYS_COMMAND` reads them from two API Credential items in the
`Personal` vault:

| Item | Field | Value |
| --- | --- | --- |
| `scratch-aws` | `username` | AWS access key ID |
| `scratch-aws` | `credential` | AWS secret access key |
| `scratch-azure-openai` | `credential` | Azure OpenAI key |

Anything on the VM can use these keys, so create an AWS key that may only call
Bedrock. Any command that prints the three values, one per line in this order,
works. If it fails, `up` prints a note and continues. The keys travel like the
GitHub token, only on stdin over SSH. On the VM they are in
`~/.aws/credentials`, which is replaced as a whole, and
`~/.config/azure-openai/api-key` (both mode 0600).

`claude` and `codex` use your subscriptions. Log in once per VM, on the VM;
both print a link to open in the browser on your Mac:

```sh
claude auth login
codex login --device-auth
```

## Concurrency

Operations on one name exclude each other: a second `up` or `down` of the same
name fails at once with "another scratch operation is running". Different names
run in parallel; they only wait briefly for each other while the shared network
is applied. Interrupting `scratch` (Ctrl-C) passes SIGINT to the running
command and gives it time to finish, so OpenTofu can still write its state.

## Troubleshooting

Every failure prints the operation log and the command that continues from
where it stopped. `scrat list` shows each record's phase and last error next
to the live VM status.

| Symptom | Meaning and fix |
| --- | --- |
| `gcloud has no valid credentials` | Run `gcloud auth login`, then repeat the command. |
| `missing IAM permissions` | The listed permissions are needed on the project; nothing was created. |
| `not enough CPU quota` | Pick another `--zone` or `--machine-type`, or free quota. |
| `SSH ... not ready` | IAP or the guest is slow or broken; `scrat up NAME` retries, the log has the SSH error. |
| `ssh scratch-NAME`: `Permission denied (publickey)` with a 1Password key | The 1Password SSH agent is off or locked, or the item is not in a vault it serves; `SSH_AUTH_SOCK="$HOME/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock" ssh-add -l` should list `scratch-NAME`. |
| `attach`: `the VM's SSH key is not in the key store` | The VM still uses a key file; run `scrat up NAME` once on the creating Mac (with `SCRATCH_SSH_VAULT` set) to move it to 1Password. |
| `scratch network`: `exists but was not created by scratch` | A network or firewall named `nixscratch…` exists without scratch's description; scratch never adopts or changes it. |
| `up`/`down`: `attached here` | This Mac only attached to the VM; `scrat detach NAME` here, `up`/`down` on the creating Mac. |
| `bootstrap step X` failed | `scrat up NAME` resumes at X on the same VM. Logs on the guest side are in the operation log. |
| `a Rex host with this label exists` | Somebody else's host is called `scratch-NAME`; rename or remove it in Rex, then `up` again. |
| `applying would delete or replace the existing VM` | The configuration changed in a way that replaces the VM; `--replace` allows it, `down`+`up` is the clean way. |
| `list` shows `CLOUD missing` | The VM was deleted outside scratch: `up` creates a new one, `down` cleans up. |
| `list` shows `no local record` | A labeled VM this machine has no state for (another operator or machine, or deleted state). Check it, then delete it with `gcloud compute instances delete`. |
| `down` failed, phase `destroying` | Cloud deletion failed (e.g. deletion protection was turned on); state and SSH access are intact. Fix the cause, run `down` again. |
| `the VM is deleted, but local cleanup failed` | Phase `cleanup-pending`: only local files or the Rex host are left. Fix the cause (shown), run `down` again; `up` refuses until then. |
| `scratch-NAME` missing from the Rex app | The app ignores hosts added from the command line. Add it with Add Remote Host… → the tailnet address `up` printed, or `ssh://scratch-NAME` without Tailscale. |
| `joining the tailnet: ... not ready` | Nobody opened the sign-in link within 15 minutes, or the device waits for approval. Run `scrat up NAME` again for a new link. |
| `the VM's Rex server runs without Tailscale` | The profile on the VM predates `--tailscale`. Run `scrat up NAME --update` to activate it again. |
| `running a command through https://…ts.net` fails | This device is not on the tailnet, or the tailnet lacks MagicDNS or HTTPS certificates. `rex -S scratch-NAME` still works through the SSH fallback. |
| `nixscratch-NAME` left in the tailnet after `down` | `down` could not sign it out and printed a note. Remove the device in the Tailscale admin console. |
| The Rex app cannot reach the host, CLI can | The app starts ssh without the login PATH. The alias sets PATH for its ProxyCommand itself; run `scrat up NAME` to rewrite an alias from an older scratch. Check with `env -i HOME=$HOME ssh scratch-NAME true`. |
| Inside the VM: `rex -S scratch-NAME ...` fails with `lookup scratch-NAME ... server misbehaving` | `scratch-NAME` is a Rex host on the Mac, unknown on the VM. Inside the VM use `rex new` / `rex ls` without `-S`. |
| `scrat auth`: `reading the GitHub token` | `op read` failed. Check that the item `scratch-github` exists in `Personal` and the 1Password CLI integration is on; `op whoami` should show the account. A new shell is needed after `make darwin` to get the variable. |
| `no GitHub token stored for github.com` | `SCRATCH_GITHUB_TOKEN_COMMAND` is unset, so the keychain was tried. Open a new shell, or store the token in the keychain. |
| `scrat auth` fails with `HTTP 401: Bad credentials` | The token is expired, revoked or mistyped; replace it in 1Password (or the keychain item). |
| `rex is not on PATH` | Install the Rex app, which provides the `rex` command. |

To look inside a guest: `ssh scratch-NAME`, then `journalctl --user -u rex`,
`systemctl --user status rex`, `~/.local/state/scratch/ready`, and
`~/.local/share/scratch/source/`.

## Measurements

Measured on 2026-12-15 with the former default size (`e2-standard-4`, 80 GB
`pd-balanced`, `europe-west6-b`), two VMs created in parallel from the
committed tree:

| Step | Time |
| --- | --- |
| Preflight and OpenTofu apply (VM creation itself ~16 s) | ~20 s |
| Boot, host keys published, first SSH through IAP | ~35 s |
| Bootstrap: Nix install, caches, Home Manager (10.7 GiB closure, all from binary caches) | 3.3–3.7 min |
| Rex registration and probe | ~3 s |
| **`scrat up`, cold, total** | **4m20s and 4m52s** |
| `scrat up` of a ready VM (reconcile, Rex probe) | ~8 s |
| `scrat up --update` adding the Docker step and clones to a ready VM | 1m13s |
| `scrat down` (instance deletion dominates) | ~63 s |

The source snapshot is about 150 KB. The first `nvim` start on a new VM installs
and compiles the Neovim configuration's plugins, which takes several minutes;
the readiness check deliberately does not do that.

## Costs

List prices for `europe-west6` (Zurich) on 2026-12-15, without discounts:

| Resource | Price | Default VM |
| --- | --- | --- |
| E2 vCPU | $0.0286 per hour | 8 × = $0.229/h |
| E2 memory | $0.0038 per GiB-hour | 32 GiB = $0.122/h |
| Balanced persistent disk | $0.13 per GB-month | 80 GB = $0.014/h |
| External IPv4 on a running VM | $0.005 per hour | $0.005/h |

So about **$0.37 per hour, $8.90 per day** while a VM exists; scratch has no
stopped state, and `down` ends all of it. The shared network, subnet and
firewall cost nothing. IAP TCP forwarding and inbound traffic (the cache
downloads) are free; outbound traffic is negligible for terminal use.

## Limitations

- State is local: other machines can attach to a VM (with the key in
  1Password) but not update or delete it (see Local state). A GCS backend
  would lift this.
- There is no automatic expiry; a forgotten VM costs money until `down`.
- `claude` and `codex` need a browser login on each new VM. scratch hands over
  only the GitHub token and the API keys you configure (see Agent logins).
- Ubuntu plus Nix is installed on every launch; a baked NixOS image would cut
  the bootstrap time.
- In OS Login mode (not enforced in `chipmind-staging` today, so untested
  against a real project) the login shell stays bash; `~/.bashrc` loads the
  Home Manager environment instead.

## Validation

`nix build .#scrat` runs the Go tests; `nix build .#checks.<system>.scratch-static`
validates the OpenTofu configurations offline and shellchecks the guest scripts. Both run in CI and cover the lifecycle state machine with fakes: resume after
every failure point, repeated `up`/`down`, external deletion, failed destroy,
cleanup tombstones, Rex repair and foreign hosts, locking, source snapshots and
the SSH config edits.

Checks that create billable resources are never part of CI. Run them by hand,
and confirm that nothing is left afterwards:

```sh
scrat up smoke && rex -S scratch-smoke ls && scrat down smoke
gcloud compute instances list --filter=labels.managed-by=scratch   # expect nothing
gcloud compute disks list --filter=labels.managed-by=scratch       # expect nothing
```

The full acceptance run was done this way on
2026-12-15: two parallel instances, repeated `up`, conflicting `up`/`down`,
interrupted bootstrap resumed on the same VM, `down` after a failed bootstrap,
Rex host removed and repaired, client disconnect, guest reboot (Rex back by
itself), external deletion, failed cloud deletion (deletion protection),
failed local cleanup (immutable file) and repeated `down`.
