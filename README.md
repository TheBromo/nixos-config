## My Nixos config

Google Cloud tools (`gcloud`, `gsutil`, `bq`, and the GKE authentication plugin)
are included in the Terraform Home Manager module on Linux and macOS.
Apply the configuration with `make darwin` on macOS or `make home` on Linux.

To access [chipmind-staging](https://console.cloud.google.com/welcome?project=chipmind-staging):

```sh
gcloud auth login
gcloud config set project chipmind-staging
gcloud projects describe chipmind-staging
```

For local applications or Terraform using Application Default Credentials:

```sh
gcloud auth application-default login
gcloud auth application-default set-quota-project chipmind-staging
```

