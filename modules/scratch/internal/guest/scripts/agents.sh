#!/bin/sh
# Stores the API keys for claude_api (Amazon Bedrock) and codex_api (Azure
# OpenAI) where the two commands look for them. It replaces both files.
#
# Usage: agents.sh
# Standard input has three lines: the AWS access key ID, the AWS secret access
# key and the Azure OpenAI key.
set -eu
read -r aws_id
read -r aws_secret
read -r azure_key
umask 077
mkdir -p "$HOME/.aws" "$HOME/.config/azure-openai"
printf '[default]\naws_access_key_id = %s\naws_secret_access_key = %s\n' \
  "$aws_id" "$aws_secret" >"$HOME/.aws/credentials"
printf '%s\n' "$azure_key" >"$HOME/.config/azure-openai/api-key"
