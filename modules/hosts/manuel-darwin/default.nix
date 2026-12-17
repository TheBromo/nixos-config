{ self, inputs, ... }:
{
  flake.homeConfigurations =
    let
      mkDarwinConfiguration =
        extraModules:
        inputs.home-manager.lib.homeManagerConfiguration {
          pkgs = inputs.nixpkgs.legacyPackages.aarch64-darwin;
          extraSpecialArgs = {
            inherit self inputs;
          };
          modules = [ self.homeModules.manuelDarwinConfiguration ] ++ extraModules;
        };
    in
    {
      manuel-darwin = mkDarwinConfiguration [
        {
          # On the same disk as the worktrees, so that uv clones packages into
          # each .venv instead of copying them. uv fails without that disk.
          xdg.configFile."uv/uv.toml".text = ''
            cache-dir = "/Volumes/Development/.cache/uv"
          '';
        }
      ];
      manuel-darwin-macbook-pro = mkDarwinConfiguration [
        ({ config, ... }: {
          worktrees.directory = "${config.home.homeDirectory}/Development/Worktrees";
        })
      ];
    };
}
