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
        self.homeModules.gitCrypt
      ];

      home = {
        username = "manuel";
        homeDirectory = "/home/manuel";
        stateVersion = "24.11";
        keyboard = {
          options = [ "caps:escape" ];
        };
      };

      programs.home-manager.enable = true;
    };
}
