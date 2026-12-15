{ self, ... }:
{
  flake.homeModules.manuelConfiguration =
    { pkgs, ... }:
    {
      nixpkgs.config.allowUnfree = true;

      imports = [
        (self.lib.gitModule { signing = false; })
        (self.lib.nixSettingsModule { })
        self.homeModules.headless
        (self.lib.ghosttyModule { isDarwin = false; })
        self.homeModules.TX-02
      ];

      home = {
        username = "manuel";
        homeDirectory = "/home/manuel";
        stateVersion = "24.11";
        keyboard = {
          options = [ "caps:escape" ];
        };
        packages = [
          pkgs.git-crypt
        ];
      };

      programs.home-manager.enable = true;
    };
}
