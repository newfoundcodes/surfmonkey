{
  description = "Surfmonkey - headless Chromium as an HTTP API";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        # nixpkgs 26.11 dropped x86_64-darwin; nixpkgs-26.05-darwin still has it.
        "aarch64-darwin"
      ];
      forAllSystems = f: lib.genAttrs systems (system: f system nixpkgs.legacyPackages.${system});

      # The flake builds the checkout it is part of. A tag is not visible to Nix,
      # so the version is the date of the snapshot, as nixpkgs does for
      # projects it packages without a release.
      date = self.lastModifiedDate or "19700101000000";
      version = "0-unstable-${builtins.substring 0 4 date}-${builtins.substring 4 2 date}-${builtins.substring 6 2 date}";
      commit = self.rev or self.dirtyRev or "unknown";
      mk = pkgs: pkgs.callPackage ./packaging/nix/package.nix { inherit version commit; };
    in
    {
      packages = forAllSystems (
        _system: pkgs: rec {
          surfmonkey = mk pkgs;
          # Without the browser: bring your own and set browser.path.
          slim = surfmonkey.override { withChromium = false; };
          default = surfmonkey;
        }
      );

      apps = forAllSystems (
        system: _pkgs: {
          default = {
            type = "app";
            program = lib.getExe self.packages.${system}.surfmonkey;
            meta.description = "Run the Surfmonkey server";
          };
        }
      );

      overlays.default = final: _prev: { surfmonkey = mk final; };

      devShells = forAllSystems (
        _system: pkgs: {
          default = pkgs.mkShell {
            packages =
              with pkgs;
              [
                go
                gopls
                golangci-lint
                nfpm
                kubernetes-helm
                shellcheck
                nodejs
              ]
              ++ lib.optionals stdenv.hostPlatform.isLinux [ chromium ];
          };
        }
      );

      checks = forAllSystems (
        system: pkgs: {
          # Builds, and the binary runs.
          surfmonkey = self.packages.${system}.slim;
          runs = pkgs.runCommand "surfmonkey-runs" { nativeBuildInputs = [ self.packages.${system}.slim ]; } ''
            surfmonkey version | tee version.txt
            grep -q surfmonkey version.txt
            touch $out
          '';
        }
        // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          # The wrapper points the binary at the Chromium of nixpkgs.
          wrapper = pkgs.runCommand "surfmonkey-wrapper" { } ''
            grep -q 'SURFMONKEY_BROWSER_PATH' ${self.packages.${system}.surfmonkey}/bin/surfmonkey
            grep -q '${lib.getExe pkgs.chromium}' ${self.packages.${system}.surfmonkey}/bin/surfmonkey
            touch $out
          '';
        }
      );
    };
}
