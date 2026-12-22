# The surfmonkey package for Nix: the slim build of the binary (no browser
# embedded in it), wrapped so that it runs the Chromium of nixpkgs. The binary
# of the release embeds Chrome for Testing, which does not run on NixOS (it is
# not linked against the store), so Nix does not use it.
#
#   nix run github:newfoundcodes/surfmonkey
#   nix build .#surfmonkey          # or .#slim, which does not depend on Chromium
#
# Another browser: surfmonkey.override { chromium = pkgs.google-chrome; }; none:
# surfmonkey.override { withChromium = false; }, then set browser.path.
{
  lib,
  stdenv,
  buildGoModule,
  installShellFiles,
  makeWrapper,
  chromium,
  withChromium ? stdenv.hostPlatform.isLinux,
  version ? "0-unstable",
  commit ? "unknown",
}:

buildGoModule {
  pname = "surfmonkey";
  inherit version;

  # Only what the build and the install need, so that a change to the
  # documentation or the CI does not rebuild the package.
  src = lib.fileset.toSource {
    root = ../..;
    fileset = lib.fileset.unions [
      ../../go.mod
      ../../go.sum
      ../../cmd
      (lib.fileset.difference ../../internal (lib.fileset.maybeMissing ../../internal/bundled/assets))
      ../../packaging/linux/man
      ../../packaging/linux/completions
    ];
  };

  # Changes with go.mod and go.sum; packaging/nix/update-vendor-hash.sh
  # computes it, and CI fails when it is stale.
  vendorHash = "sha256-fQwxSmeDCEHELtFJkwEiAfa987+e/V59CsizaetndGg=";

  subPackages = [ "cmd/surfmonkey" ];
  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
    "-X github.com/newfoundcodes/surfmonkey/internal/version.Version=${version}"
    "-X github.com/newfoundcodes/surfmonkey/internal/version.Commit=${commit}"
    "-X github.com/newfoundcodes/surfmonkey/internal/version.BuiltBy=nix"
  ];

  nativeBuildInputs = [ installShellFiles ] ++ lib.optionals withChromium [ makeWrapper ];

  # The tests need a browser, a network and more than the sandbox allows; the
  # project's CI runs them.
  doCheck = false;

  postInstall =
    ''
      installManPage packaging/linux/man/*.1
      installShellCompletion --cmd surfmonkey \
        --bash packaging/linux/completions/surfmonkey.bash \
        --zsh packaging/linux/completions/_surfmonkey \
        --fish packaging/linux/completions/surfmonkey.fish
    ''
    + lib.optionalString withChromium ''
      wrapProgram $out/bin/surfmonkey \
        --set-default SURFMONKEY_BROWSER_SOURCE system \
        --set-default SURFMONKEY_BROWSER_PATH ${lib.getExe chromium}
    '';

  meta = {
    description = "Headless Chromium as an HTTP API";
    homepage = "https://surfmonkey.newfoundcodes.com";
    license = lib.licenses.agpl3Only;
    mainProgram = "surfmonkey";
    platforms = lib.platforms.unix;
  };
}
