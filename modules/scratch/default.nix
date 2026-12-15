# The `scratch` CLI: one-command disposable development VMs on GCP.
# See docs/scratch-vms.md.
#
#   nix build .#scratch     the CLI (Go, stdlib only; `go test` runs in checkPhase)
#   homeModules.scratch     installs it
{ self, ... }:
{
  perSystem =
    { pkgs, lib, ... }:
    let
      # OpenTofu with the Google provider bundled, so `tofu init` needs no
      # registry access and the provider version is pinned by flake.lock.
      tofu = pkgs.opentofu.withPlugins (p: [ p.hashicorp_google ]);
    in
    {
      packages.scratch = pkgs.buildGoModule {
        pname = "scratch";
        version = "0.1.0";
        src = lib.fileset.toSource {
          root = ./.;
          fileset = lib.fileset.unions [
            ./go.mod
            ./cmd
            ./internal
            ./tofu
          ];
        };
        vendorHash = null;
        # internal/source tests run git against a temporary repository.
        nativeCheckInputs = [ pkgs.git ];
        subPackages = [ "cmd/scratch" ];
        ldflags = [
          "-s"
          "-w"
          "-X main.tofuPath=${lib.getExe tofu}"
        ];
        meta = {
          description = "Disposable Home Manager development VMs on GCP";
          mainProgram = "scratch";
        };
      };

      # `tofu validate` of both configurations, offline in the sandbox, and
      # shellcheck of the guest bootstrap scripts.
      checks.scratch-static =
        pkgs.runCommand "scratch-static"
          {
            nativeBuildInputs = [
              tofu
              pkgs.shellcheck
            ];
          }
          ''
            shellcheck ${./internal/guest/scripts}/*.sh
            for config in foundation instance; do
              cp -r ${./tofu}/$config "$TMPDIR/$config"
              chmod -R u+w "$TMPDIR/$config"
              (cd "$TMPDIR/$config" && tofu init -backend=false -input=false -no-color >/dev/null && tofu validate -no-color)
            done
            touch $out
          '';
    };

  flake.homeModules.scratch =
    { pkgs, ... }:
    {
      home.packages = [ self.packages.${pkgs.stdenv.hostPlatform.system}.scratch ];
    };
}
