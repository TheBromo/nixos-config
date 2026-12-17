# Turns an attribute set into the activation commands that save it to a macOS
# preferences domain, one `defaults write` per key.
#
# Writing key by key leaves every other key in the domain alone, so an app
# keeps the state it saves there itself (window frames, caches and the like).
# The type flag comes from the Nix value: an app reading a key with one type
# ignores a value saved with another.
{ lib, ... }:
let
  defaultsArgs =
    value:
    if builtins.isBool value then
      "-bool ${lib.boolToString value}"
    else if builtins.isInt value then
      "-int ${toString value}"
    else if builtins.isFloat value then
      "-float ${toString value}"
    else if builtins.isList value then
      "-array ${lib.escapeShellArgs value}"
    else
      "-string ${lib.escapeShellArg value}";
in
{
  flake.lib.saveAsMacSettings =
    settings: domain:
    lib.concatStrings (
      lib.mapAttrsToList (key: value: ''
        run /usr/bin/defaults write ${lib.escapeShellArg domain} ${lib.escapeShellArg key} ${defaultsArgs value}
      '') settings
    );
}
