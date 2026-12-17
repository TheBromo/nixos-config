# git-crypt looks for its key in the worktree's own git directory, so creating a
# linked worktree fails with "Unable to open key file". The patch makes it use
# the directory all worktrees share, where `git-crypt unlock` puts the key.
_: {
  flake.homeModules.gitCrypt =
    { pkgs, ... }:
    {
      home.packages = [
        (pkgs.git-crypt.overrideAttrs (old: {
          postPatch = old.postPatch + ''
            substituteInPlace commands.cpp \
              --replace-fail 'push_back("--git-dir")' 'push_back("--git-common-dir")'
          '';
        }))
      ];
    };
}
