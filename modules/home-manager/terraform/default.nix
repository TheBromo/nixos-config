{ ... }:
{
  flake.homeModules.terraform =
    { pkgs, ... }:
    {

      home = {
        packages = [
          pkgs.terraform
          # gcloud, gsutil and bq, plus kubectl authentication for GKE.
          (pkgs.google-cloud-sdk.withExtraComponents [
            pkgs.google-cloud-sdk.components.gke-gcloud-auth-plugin
          ])
          pkgs.opentofu
          pkgs.dig
          pkgs.just
          pkgs.age
        ];
      };
    };
}
