# `self.lib.scratchHome { username, homeDirectory }` builds the scratch profile
# for an arbitrary account; the `scratch` CLI evaluates it on the guest with the
# account OS Login (or instance metadata) actually provides:
#
#   nix build --impure --expr '((builtins.getFlake "path:SRC").lib.scratchHome {
#     username = "..."; homeDirectory = "..."; }).activationPackage'
#
# `homeConfigurations.scratch` is the default account, so `nix flake check` and
# the discovery-based CI build the profile like every other host.
{ self, inputs, ... }:
let
  scratchHome =
    {
      username ? "manuel",
      homeDirectory ? "/home/${username}",
      system ? "x86_64-linux",
    }:
    inputs.home-manager.lib.homeManagerConfiguration {
      pkgs = inputs.nixpkgs.legacyPackages.${system};
      extraSpecialArgs = {
        inherit self inputs;
      };
      modules = [
        self.homeModules.scratchConfiguration
        {
          home = {
            inherit username homeDirectory;
          };
        }
      ];
    };
in
{
  flake.lib.scratchHome = scratchHome;
  flake.homeConfigurations.scratch = scratchHome { };
}
