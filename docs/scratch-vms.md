# Scratch VMs

Disposable, terminal-only development VMs in GCP, configured with this
repository's headless Home Manager profile.

```sh
scratch up experiment     # create, or resume/reconcile, "experiment"
rex -S scratch-experiment # the VM as a Rex host (also in the Rex app)
ssh scratch-experiment    # SSH alias through IAP
scratch list              # local records next to the labeled VMs in the project
scratch down experiment   # delete the VM, its boot disk and local access
```

`scratch` is installed by `homeModules.scratch` (on `manuel-darwin`) and is
also available as `nix run .#scratch`.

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
   - `activate`: builds `self.lib.scratchHome` for the guest account and
     activates it; Ubuntu's skeleton dotfiles are kept as `*.pre-scratch`;
   - `shell`: makes the profile's zsh the login shell (metadata accounts);
   - `verify`: checks the toolchain as a noninteractive SSH command sees it
     and writes `~/.local/state/scratch/ready` with the snapshot ID.

7. Registers the Rex host `scratch-NAME` with the endpoint
   `ssh://scratch-NAME` and proves it works: a command started through Rex on
   the VM writes a random nonce, which is read back over SSH. (`rex hosts
   check` alone is not enough; it succeeds for unreachable hosts.) Only then is
   the VM `ready`.

The guest's Rex comes from the official flake (`inputs.rex`, pinned in
`flake.lock`): `programs.rex` installs the CLI and the SSH TERM fallback,
`services.rex` runs the personal server as the systemd user service `rex`.
Sessions survive client disconnects; after a guest reboot the service starts
again on its own. Rex uses SSH as its only transport; no Rex port is exposed.

### Rex registration

The Rex host is owned by its ID, recorded at creation. Every `up` reconciles
it without touching the guest: a host removed in Rex is added again, an edited
endpoint is reset. A host with the same label (Rex ignores case) that scratch
did not create is never edited or removed; `up` stops and says so, and `down`
leaves it alone.

Host labels sync through the Rex home, so other devices list `scratch-NAME`.
Only this machine can reach it: the SSH alias, key and IAP credentials are
local.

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

Defaults: project `chipmind-staging`, zone `europe-west6-b`, `e2-standard-4`
(4 vCPU, 16 GiB), 80 GB `pd-balanced`. Override per instance with
`--project`, `--zone`, `--machine-type`, `--disk-size`, or the environment
variables `SCRATCH_PROJECT`, `SCRATCH_ZONE`, `SCRATCH_MACHINE_TYPE`,
`SCRATCH_USER`.

## What `down` does

1. Marks the record `destroying` and runs `tofu destroy` on the instance's own
   state: exactly the VM this record created, never anything matched by name.
2. Confirms through the API that the VM (by immutable ID) and its boot disk are
   gone. Only then is the record marked `cleanup-pending`.
3. Removes the Rex host (only if it is the recorded one), then the SSH alias,
   pinned host keys, the instance's SSH identity and, in OS Login mode, the key
   on the OS Login profile.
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
  NAME/id_ed25519         the instance's own SSH identity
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

State is local to the machine that ran `up`. A second machine sees the VMs in
`scratch list` (from labels) but cannot manage them.

## Credentials

OpenTofu gets a short-lived token from `gcloud auth print-access-token` through
`GOOGLE_OAUTH_ACCESS_TOKEN` for each run; no application-default credentials
are needed, and the token is never written to state, logs or metadata. Only the
instance's public key goes into instance metadata. The SSH alias sets
`IdentityAgent none`, `IdentitiesOnly yes` and `ForwardAgent no`, so the
operator's own keys and agent are never offered to the VM. If gcloud's login
has expired, `up` fails before creating anything; run `gcloud auth login`.

## Validation

`nix build .#scratch` runs the Go tests; `nix build .#checks.<system>.scratch-static`
validates the OpenTofu configurations offline and shellchecks the guest scripts. Both run in CI. Tests that
create billable resources are never part of CI; run them by hand:

```sh
scratch up smoke && ssh scratch-smoke true && scratch down smoke
gcloud compute disks list --filter=labels.managed-by=scratch   # expect nothing
```
