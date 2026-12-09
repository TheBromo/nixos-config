# Every agent skill in one place. `agentSkills pkgs` is a single directory of
# skill folders that each agent harness (claude, codex, opencode) copies into
# its skills dir.
#   - local/:  skills written in this repo (edit them there)
#   - remotes: skills pinned from upstream repos, as { name = path-in-src; }
{ ... }:
let
  remotes = pkgs: {
    fframes = {
      src = pkgs.fetchFromGitHub {
        owner = "dmtrKovalenko";
        repo = "fframes";
        rev = "7be934292534c0e4c0e9deb44a2467dc935643d2";
        hash = "sha256-KsIB9skb54N3U9BrV26U9oW8zEA0Pi4jCZfbWRKFztg=";
      };
      skills.fframes-video = "skills/fframes-video";
      license = "LICENSE.txt";
    };

    mattpocock = {
      src = pkgs.fetchFromGitHub {
        owner = "mattpocock";
        repo = "skills";
        rev = "1fffdf0c54d934d4cde43044cdf7477ec5284dfd";
        hash = "sha256-vgoOSkP9+dSqy/O9tmJw2JdtFRptEvM0/tXEK9A6J68=";
      };
      skills = {
        ask-matt = "skills/engineering/ask-matt";
        code-review = "skills/engineering/code-review";
        codebase-design = "skills/engineering/codebase-design";
        diagnosing-bugs = "skills/engineering/diagnosing-bugs";
        domain-modeling = "skills/engineering/domain-modeling";
        grill-me = "skills/productivity/grill-me";
        grill-with-docs = "skills/engineering/grill-with-docs";
        grilling = "skills/productivity/grilling";
        handoff = "skills/productivity/handoff";
        implement = "skills/engineering/implement";
        implement-spec = "skills/engineering/implement-spec";
        improve-codebase-architecture = "skills/engineering/improve-codebase-architecture";
        pr = "skills/engineering/pr";
        prototype = "skills/engineering/prototype";
        research = "skills/engineering/research";
        retro = "skills/engineering/retro";
        setup-matt-pocock-skills = "skills/engineering/setup-matt-pocock-skills";
        tdd = "skills/engineering/tdd";
        teach = "skills/productivity/teach";
        to-questionnaire = "skills/productivity/to-questionnaire";
        to-tickets = "skills/engineering/to-tickets";
        to-spec = "skills/engineering/to-spec";
        triage = "skills/engineering/triage";
        wait-what = "skills/productivity/wait-what";
        wizard = "skills/engineering/wizard";
        writing-for-agents = "skills/productivity/writing-for-agents";
        wayfinder = "skills/engineering/wayfinder";
        git-guardrails-claude-code = "skills/misc/git-guardrails-claude-code";
      };
    };

    dotagents = {
      src = pkgs.fetchgit {
        url = "https://forgejo.www.stefanjunker.de/steveej/dotagents.git";
        rev = "f423e8c133dcfb225786e47d379b1727333f4387";
        # The rest of the repo quotes /nix/store paths, which a fixed-output
        # fetch must not contain.
        sparseCheckout = [ "skills" ];
        hash = "sha256-ekRAFjoAEpUSmGs3N+xzd1sqkAhIjmgRVFcU0puroHU=";
      };
      skills = {
        go = "skills/go";
        nix = "skills/nix";
        diagrams = "skills/diagrams";
      };
    };

    gh-stack = {
      src = pkgs.fetchFromGitHub {
        owner = "github";
        repo = "gh-stack";
        rev = "80b6d6e910cc1b7eaa26b961d7721ade21084fed";
        hash = "sha256-bctwLafwZ2MhfyfmriEZhcfO9VkMuDDH/dK7yx5GFGY=";
      };
      skills.gh-stack = "skills/gh-stack";
    };

    conventional-commits = {
      src = pkgs.fetchFromGitHub {
        owner = "dgalarza";
        repo = "claude-code-workflows";
        rev = "ce0799437dd0450c27a121df36708a930d878815";
        hash = "sha256-mGm+xNbQCXQZxURZ6BU90gvtGkDv0yV0pBFeFJbDvXw=";
      };
      skills.conventional-commits = "skills/conventional-commits";
    };

    awesome-copilot = {
      src = pkgs.fetchFromGitHub {
        owner = "github";
        repo = "awesome-copilot";
        rev = "a79765242d31b158ce279f11a88f7eb155a52aea";
        hash = "sha256-U9oc7vDMKP4cO6nZt00BMf9SUVKkt2vFLEI4sPTWia4=";
      };
      skills.conventional-branch = "skills/conventional-branch";
    };

    react-doctor = {
      src = pkgs.fetchFromGitHub {
        owner = "millionco";
        repo = "react-doctor";
        rev = "04648c5fbb38e45c3b8f252374ecaae65c241dac";
        hash = "sha256-xNVuUj62Fr/VH0Gd6IBfucSTbzU+LXHXz2sjGYZPOPs=";
      };
      skills.react-doctor = "skills/react-doctor";
    };

    # Moved out of anthropics/claude-code in Oct 2026.
    claude-plugins-official = {
      src = pkgs.fetchFromGitHub {
        owner = "anthropics";
        repo = "claude-plugins-official";
        rev = "97d48671a0c2549d39b604f82d76fbd4e73e9d6a";
        hash = "sha256-0mSq7Z0Dcr5/2G3mU1FoNLTB4Tx3tu8WWnNF4xvvS0E=";
      };
      skills.frontend-design = "plugins/frontend-design/skills/frontend-design";
    };

    vercel = {
      src = pkgs.fetchFromGitHub {
        owner = "vercel-labs";
        repo = "agent-skills";
        rev = "5a37a6329fbad3666c3207392a6a7c0110e92efb";
        hash = "sha256-gGacyJJnu1wf2y1CKGVjIyVbTOBnkly2ouYQSbgPb0E=";
      };
      skills = {
        composition-patterns = "skills/composition-patterns";
        react-best-practices = "skills/react-best-practices";
        react-view-transitions = "skills/react-view-transitions";
        web-design-guidelines = "skills/web-design-guidelines";
        writing-guidelines = "skills/writing-guidelines";
      };
    };

    # https://ui.shadcn.com/docs/skills
    shadcn = {
      src = pkgs.fetchFromGitHub {
        owner = "shadcn-ui";
        repo = "ui";
        rev = "c666d3cf934de461faf5ebfb24717cf06ab3bbd5";
        hash = "sha256-IdL5yFhK+9tZpRX8Z7bxokyRHI0TH5ASyh12dhSoMdo=";
      };
      skills.shadcn = "skills/shadcn";
      # The skill dir has no license of its own; ship the repo's with it.
      license = "LICENSE.md";
    };

    modern-web-guidance = {
      src = pkgs.fetchFromGitHub {
        owner = "GoogleChrome";
        repo = "modern-web-guidance";
        rev = "583b65a74d801452949eee62242c1e432b804b1e";
        hash = "sha256-CtrjFxqTNEYAeRV6H5crXE5QHb8bW0hM/hfuOIvH/DE=";
      };
      skills.modern-web-guidance = "skills/modern-web-guidance";
      # The skill dir has no license of its own; ship the repo's with it.
      license = "LICENSE";
    };

    cloudflare-security-audit = {
      src = pkgs.fetchFromGitHub {
        owner = "cloudflare";
        repo = "security-audit-skill";
        rev = "c1c8a8c1471069fb0e188eeaff69b8e8db6564a8";
        hash = "sha256-oVVACjotkHvllQGxEP8yWaEt4c3GxT0d909TUM5P3NM=";
      };
      skills.security-audit = "skills/security-audit";
      # The skill dir has no license of its own; ship the repo's with it.
      license = "LICENSE";
    };

    # Caveman's "small rock": the skills that
    # `npx skills add JuliusBrussee/caveman -g` would install. cavecrew is left
    # out: it only delegates to the cavecrew-* subagents, which belong to the
    # plugins and are not installed.
    caveman = {
      src = pkgs.fetchFromGitHub {
        owner = "JuliusBrussee";
        repo = "caveman";
        rev = "c5fea1e0b4f1a619f1c92f0ca5faa78d746bff97";
        hash = "sha256-Hra/NLY0SHebQ/UtflCmbmQ2+jGlYnNFcRpi0lqNTpE=";
      };
      skills = pkgs.lib.genAttrs [
        "caveman"
        "caveman-commit"
        "caveman-review"
        "caveman-help"
        "caveman-stats"
        "caveman-compress"
      ] (name: "skills/${name}");
    };
  };
in
{
  flake.lib.agentSkills =
    pkgs:
    let
      inherit (pkgs) lib;

      copyRemote =
        _: remote:
        lib.mapAttrsToList (name: path: ''
          cp -r --no-preserve=mode ${remote.src}/${path} $out/${name}
          ${lib.optionalString (remote ? license) "cp ${remote.src}/${remote.license} $out/${name}/LICENSE"}
        '') remote.skills;

      names =
        builtins.attrNames (builtins.readDir ./local)
        ++ lib.concatMap (r: builtins.attrNames r.skills) (builtins.attrValues (remotes pkgs));
      duplicates = lib.unique (lib.filter (n: lib.count (m: m == n) names > 1) names);
    in
    assert lib.assertMsg (
      duplicates == [ ]
    ) "agentSkills: skill names defined twice: ${toString duplicates}";
    pkgs.runCommand "agent-skills" { } ''
      mkdir -p $out
      cp -r --no-preserve=mode ${./local}/. $out/
      ${lib.concatStrings (lib.flatten (lib.mapAttrsToList copyRemote (remotes pkgs)))}
    '';
}
