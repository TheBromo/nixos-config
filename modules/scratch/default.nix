# The `scrat` command-line tool, which creates disposable development VMs on
# GCP with one command. The user guide is docs/scratch-vms.md.
#
#   nix build .#scrat   builds the tool (Go standard library only). The build
#                       also runs `go test`.
#   homeModules.scrat   installs it with Home Manager.
{ self, ... }:
{
  perSystem =
    { pkgs, lib, ... }:
    let
      # OpenTofu with the Google provider already included. `tofu init` then
      # needs no download from the provider registry, and flake.lock pins the
      # provider version.
      tofu = pkgs.opentofu.withPlugins (p: [ p.hashicorp_google ]);
    in
    {
      packages.scrat = pkgs.buildGoModule {
        pname = "scrat";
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
        # The internal/source tests run git in a temporary repository.
        nativeCheckInputs = [ pkgs.git ];
        subPackages = [ "cmd/scrat" ];
        ldflags = [
          "-s"
          "-w"
          "-X main.tofuPath=${lib.getExe tofu}"
        ];
        meta = {
          description = "Disposable Home Manager development VMs on GCP";
          mainProgram = "scrat";
        };
      };

      # Static checks: `tofu validate` on both OpenTofu configurations, run
      # offline in the build sandbox, and shellcheck on the scripts that set
      # up the VM.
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

  flake.homeModules.scrat =
    { pkgs, ... }:
    {
      home.packages = [ self.packages.${pkgs.stdenv.hostPlatform.system}.scrat ];
    };
}
