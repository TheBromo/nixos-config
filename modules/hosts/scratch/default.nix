# `self.lib.scratchHome { username, homeDirectory }` builds the scratch profile
# for any account. The account name is only known on the VM itself: it comes
# from OS Login or from the instance metadata. So the `scrat` CLI builds the
# profile on the VM, roughly like this:
#
#   nix build --impure --expr '((builtins.getFlake "path:SRC").lib.scratchHome {
#     username = "..."; homeDirectory = "..."; }).activationPackage'
#
# With `tailnetName`, the VM's Rex server also joins the operator's tailnet
# as a device of that name (`scrat up --tailscale`). The server asks for a
# Tailscale sign-in the first time it starts.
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
      tailnetName ? null,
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
      ]
      ++ inputs.nixpkgs.lib.optional (tailnetName != null) {
        services.rex.tailscale = {
          enable = true;
          hostname = tailnetName;
        };
      };
    };
in
{
  flake.lib.scratchHome = scratchHome;
  flake.homeConfigurations.scratch = scratchHome { };
}
