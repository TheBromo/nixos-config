# Formatting via treefmt-nix.
#
#   nix fmt                              format the whole repository
#   nix build .#checks.<system>.treefmt  verify formatting (used by CI)
{ inputs, ... }:
{
  imports = [ inputs.treefmt-nix.flakeModule ];

  perSystem =
    { pkgs, ... }:
    {
      treefmt = {
        projectRootFile = "flake.nix";

        programs.nixfmt.enable = true;
        programs.yamlfmt.enable = true;
        programs.gofumpt.enable = true;
        # Formats .tf files with OpenTofu, using the same rules as
        # `terraform fmt`.
        programs.terraform = {
          enable = true;
          package = pkgs.opentofu;
        };

        settings.global.excludes = [
          # git-crypt encrypted, must never be rewritten
          "secrets/**"
          "secret-key"
          "*.lock"
          "*.png"
          "*.jpg"
          "*.tar.xz"
          ".DS_Store"
        ];
      };
    };
}
