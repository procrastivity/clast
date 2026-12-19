{
  # Generated from contrib/binary-flake.nix.in on main by
  # contrib/promote-stable (stable, bin-vX.Y.Z; once per release) and
  # contrib/publish-unstable (unstable; once per build). Do not edit.
  description = "clast unstable v0.2.2-22-gad495ec, prebuilt binaries";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/7c8764b7c7b09b34f632464276218ef9090eaa11";

  outputs = { self, nixpkgs }:
    let
      version = "0.2.2-22-gad495ec";

      # Each build publishes these binaries and no others, so other
      # systems get no package here. To build from source, use the flake
      # on main or at a release tag instead of this branch.
      assets = {
        x86_64-linux = { name = "clast-linux-amd64"; hash = "sha256-Pq0ILz0TWxiEQfrb/YgZSdJU0y/ugKEuXsFNyTnfL0c="; };
        aarch64-darwin = { name = "clast-darwin-arm64"; hash = "sha256-Q8SN0LV9r0Z+mpAyheAjmBw0JevlHKC4hOS3NaSj2KI="; };
      };

      forEachSystem = nixpkgs.lib.genAttrs (builtins.attrNames assets);
    in
    {
      packages = forEachSystem (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          asset = assets.${system};
        in
        {
          default = pkgs.stdenvNoCC.mkDerivation {
            pname = "clast";
            inherit version;
            src = pkgs.fetchurl {
              url = "https://github.com/procrastivity/clast/releases/download/unstable-202612191046-ad495ec/${asset.name}";
              inherit (asset) hash;
            };
            dontUnpack = true;
            # The binary embeds its assets, so the share/ tree that the
            # source flake installs is not needed here.
            installPhase = ''
              runHook preInstall
              install -Dm755 "$src" "$out/bin/clast"
              runHook postInstall
            '';
            meta = {
              mainProgram = "clast";
              platforms = [ system ];
              sourceProvenance = [ nixpkgs.lib.sourceTypes.binaryNativeCode ];
            };
          };
        });

      overlays.default = final: prev: {
        "clast" = self.packages.${prev.system}.default;
      };
    };
}
