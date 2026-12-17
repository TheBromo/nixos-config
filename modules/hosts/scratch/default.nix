# `self.lib.scratchHome { username, homeDirectory }` builds the scratch profile
# for any account. The account name is only known on the VM itself: it comes
# from OS Login or from the instance metadata. So the `scrat` CLI builds the
# profile on the VM, roughly like this:
#
#   nix build --impure --expr '((builtins.getFlake "path:SRC").lib.scratchHome {
#     username = "..."; homeDirectory = "..."; }).activationPackage'
#
# `homeConfigurations.scratch` is the same profile for the default account
# "manuel". It lets `nix flake check` and CI, which build every entry in
# homeConfigurations, build this profile like any other host.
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
