---
title: Package managers
description: Installing and updating Surfmonkey with apt, dnf, Homebrew, Scoop, winget, the AUR and Nix, how the release publishes to each of them, and why there is no Snap or Flatpak.
sidebar:
  order: 1.5
keywords: [apt, dnf, yum, repository, gpg, homebrew, tap, scoop, bucket, winget, aur, arch, nix, flake, snap, flatpak, package manager, signed repository, s3, r2]
---

Every release already carries installers (`.deb`, `.rpm`, `.msi`, `.pkg`) and archives. The pipeline can also put them into the package managers people use to install and update software, so that `apt upgrade`, `brew upgrade` or `winget upgrade` keep Surfmonkey current. This page shows what a user types for each, and what the person who runs the project's releases has to set up.

:::caution[The repository ships the automation, not the accounts]
Which of these channels exist for a given release depends on whoever publishes it: each needs a bucket, a tap, a key or an account that only they can create. The release workflow skips every channel that has not been set up, and says which one it skipped. The commands below are the ones a channel answers to once it exists; the [release page](https://github.com/newfoundcodes/surfmonkey/releases) always has the installers themselves.
:::

| Channel | Installs | Service | Built by |
| --- | --- | --- | --- |
| [apt](#apt-debian-ubuntu) | the `.deb`, from a signed repository | the systemd unit is enabled, not started | `repositories.yml`, `packaging/repos/` |
| [dnf and yum](#dnf-fedora-rhel) | the `.rpm`, from a signed repository | same | same |
| [Homebrew](#homebrew-macos-and-linux) | the release archive | `brew services` | `manifests.yml`, `packaging/homebrew/` |
| [Scoop](#scoop-windows) | the zip, no service | none: use the MSI for a service | `manifests.yml`, `packaging/scoop/` |
| [winget](#winget-windows) | the `.msi`, which registers the Windows service | the service is installed, stopped | `manifests.yml`, `packaging/winget/` |
| [AUR](#arch-linux-aur) | the release archive as `surfmonkey-bin` | the systemd unit is installed, not enabled | `manifests.yml`, `packaging/aur/` |
| [Nix](#nix) | a build from source, with the Chromium of nixpkgs | none | `flake.nix`, `nix.yml` |

All of them install the same binary as the other installers (the browser is inside it, except with Nix), with the same layout and configuration. They differ in who vouches for the files: apt and dnf verify the **repository's signing key**, the other package managers verify the **checksums** in a manifest, and the manifests carry the checksums of the release's own `SHA256SUMS`, which the pipeline only reads after verifying its [Sigstore signature](/deployment/verifying-releases/).

## apt (Debian, Ubuntu)

```sh
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSL https://packages.example.com/surfmonkey-archive-keyring.asc -o /etc/apt/keyrings/surfmonkey.asc
gpg --show-keys --fingerprint /etc/apt/keyrings/surfmonkey.asc     # compare with the fingerprint the project publishes
sudo curl -fsSL https://packages.example.com/apt/surfmonkey.sources -o /etc/apt/sources.list.d/surfmonkey.sources
sudo apt update
sudo apt install surfmonkey
sudo systemctl start surfmonkey      # after editing /etc/surfmonkey/config.yaml
```

`packages.example.com` stands for the address the repository is served at; the release notes and the project's README give the real one. The key is trusted for this repository only (`Signed-By` in the `.sources` file), never for the whole system. The repository has the suite `stable`, the component `main` and the architectures `amd64` and `arm64`, and keeps the newest few stable releases, so `apt install surfmonkey=<version>-1` works for those.

## dnf (Fedora, RHEL)

```sh
sudo curl -fsSL https://packages.example.com/rpm/surfmonkey.repo -o /etc/yum.repos.d/surfmonkey.repo
sudo dnf install surfmonkey        # the first time, dnf shows the key's fingerprint and asks to import it
sudo systemctl start surfmonkey    # after editing /etc/surfmonkey/config.yaml
```

The repository is one for `x86_64` and `aarch64`; clients take their own. Packages are signed (`gpgcheck=1`) and so is the metadata (`repo_gpgcheck=1`). The packages in the repository are signed copies of the ones on the release page: they differ by the signature and by nothing else. Compare the fingerprint dnf shows with the one the project publishes before you accept it.

## Homebrew (macOS and Linux)

```sh
brew install newfoundcodes/tap/surfmonkey
brew services start surfmonkey
```

The tap is a repository named `homebrew-tap` whose `Formula/surfmonkey.rb` the release workflow updates; `newfoundcodes/tap` is the name the project's own tap would have. The formula installs the release archive for your platform, with the manual pages and the shell completions, and defines the service. `brew upgrade surfmonkey` updates it. See [macOS](/deployment/macos/#homebrew) for where things live.

## Scoop (Windows)

```powershell
scoop bucket add surfmonkey https://github.com/newfoundcodes/scoop-bucket
scoop install surfmonkey/surfmonkey
```

Scoop installs the binary from the zip archive and puts it on the `PATH`. It does not register a Windows service (Scoop installs without administrator rights); for a service, install the MSI (see winget below). `scoop update surfmonkey` updates it; the manifest also carries `checkver` and `autoupdate`, so a bucket that runs Scoop's own updater needs no help from the release.

## winget (Windows)

```powershell
winget install NewFoundCodes.Surfmonkey
```

winget installs the MSI, so you get the **Surfmonkey** Windows service (stopped; edit `C:\ProgramData\Surfmonkey\config.yaml`, then `sc start Surfmonkey`). See [Windows service](/deployment/windows-service/). `winget upgrade NewFoundCodes.Surfmonkey` updates it.

## Arch Linux (AUR)

```sh
yay -S surfmonkey-bin          # or any AUR helper, or: git clone https://aur.archlinux.org/surfmonkey-bin.git && makepkg -si
sudo systemctl enable --now surfmonkey
```

`surfmonkey-bin` installs the release archive: the binary, the systemd unit, the sysusers and tmpfiles configuration for the `surfmonkey` account and its directories, the configuration under `/etc/surfmonkey/` (kept across upgrades), the man pages and the completions. Its install script unpacks and verifies the browser as the service user, as the Debian and RPM packages do. The project ships only this binary package.

## Nix

```sh
nix run github:newfoundcodes/surfmonkey -- serve
nix profile install github:newfoundcodes/surfmonkey
```

```nix
# NixOS or home-manager, with the flake as an input
nixpkgs.overlays = [ inputs.surfmonkey.overlays.default ];
environment.systemPackages = [ pkgs.surfmonkey ];
```

The flake builds the Go module from source (`buildGoModule`, a slim binary) and wraps it so that it drives **the Chromium of nixpkgs** (`SURFMONKEY_BROWSER_SOURCE=system`, `SURFMONKEY_BROWSER_PATH` pointing into the store), so the browser's version is the one your nixpkgs has, not the Chrome for Testing build the other installers embed, and the browser's security updates come with nixpkgs. `packages.<system>.slim` is the binary alone, for a browser of your own.

- Supported systems are `x86_64-linux`, `aarch64-linux` and `aarch64-darwin`. The wrapper that points the binary at nixpkgs' Chromium is built on Linux only; on macOS the package is the slim binary, so install a browser and set `browser.path`.
- The version is `0-unstable-<date of the snapshot>`: Nix does not see git tags.
- There is no NixOS module; write a systemd unit around `${pkgs.surfmonkey}/bin/surfmonkey serve`.
- The repository does not commit a `flake.lock`: your own flake pins `nixpkgs` for you. Whoever changes `go.mod` or `go.sum` runs `packaging/nix/update-vendor-hash.sh`, and the *Nix* workflow fails when that was forgotten.

## Setting the channels up

This part is for whoever runs the project's releases. Each channel is switched on by a repository **variable** (Settings, Secrets and variables, Actions, Variables) and works with the **secrets** next to it; a channel without its variable is skipped, and a channel with its variable but without a secret fails the job with a message that names what is missing. The same workflows run from the *Actions* tab for a release that already exists (*Run workflow*, with the version), which is how a channel that was set up late is brought up to date.

| Channel | Variables | Secrets | What has to exist first |
| --- | --- | --- | --- |
| apt and dnf | `PACKAGES_BUCKET`, `PACKAGES_BASE_URL`, `PACKAGES_GPG_FINGERPRINT`; optional `PACKAGES_ENDPOINT`, `PACKAGES_PREFIX`, `PACKAGES_REGION`, `PACKAGES_KEEP` (default 5) | `PACKAGES_GPG_PRIVATE_KEY`, `PACKAGES_GPG_PASSPHRASE` (if the key has one), `PACKAGES_AWS_ACCESS_KEY_ID`, `PACKAGES_AWS_SECRET_ACCESS_KEY` | A publicly readable S3-compatible bucket served over HTTPS at `PACKAGES_BASE_URL`, and a signing key made for this |
| Homebrew | `HOMEBREW_TAP` (`owner/homebrew-tap`) | `HOMEBREW_TAP_TOKEN` | The tap repository, and a token that can push to it |
| Scoop | `SCOOP_BUCKET` (`owner/scoop-bucket`) | `SCOOP_BUCKET_TOKEN` | The bucket repository, and a token that can push to it |
| AUR | `AUR_PACKAGE` (`surfmonkey-bin`), `AUR_COMMIT_EMAIL`; optional `AUR_COMMIT_USERNAME` | `AUR_SSH_PRIVATE_KEY` | An AUR account whose profile has the matching public key |
| winget | `WINGET_PUBLISH` (`true`); optional `WINGET_FORK_USER` (default: the repository owner) | `WINGET_TOKEN` | The package in `microsoft/winget-pkgs` (the first version is submitted by hand), a fork of that repository under `WINGET_FORK_USER`, and a classic token with the `public_repo` scope |

**Tokens for the tap and the bucket** are fine-grained personal access tokens (or those of a bot account) with *Contents: read and write* on that one repository. The workflow sends the token as an HTTP header and masks it in the log; the push script is `packaging/manifests/push.sh`, and it commits nothing when the files are what the repository already has.

**The signing key** is made for this repository and for nothing else, with RSA 4096 (the one that every supported `apt` and `rpm` can verify):

```sh
gpg --quick-generate-key "Surfmonkey Packages <packages@example.com>" rsa4096 sign 3y
gpg --armor --export-secret-keys <fingerprint>     # the value of PACKAGES_GPG_PRIVATE_KEY
```

`PACKAGES_GPG_FINGERPRINT` is the fingerprint of the primary key. The workflow refuses to sign with a key whose fingerprint is not the one the variable says, and checks the published repository against it after the upload. Publish the fingerprint where users can compare it (the README and the release notes), because a user who downloads the key from the same place as the packages learns nothing from the signature. Extend the key's expiry before it passes (`gpg --quick-set-expire`) and run the workflow again; replacing the key means every user installs the new one. [`packaging/repos/README.md`](https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/repos/README.md) describes the repositories and the scripts that build them.

**The bucket** has to take packages over 100 MB (they carry Chromium), which rules out hosts with a file size limit such as GitHub Pages. Amazon S3, Cloudflare R2, Backblaze B2, Google Cloud Storage in interoperability mode and MinIO all work through `PACKAGES_ENDPOINT`; set `PACKAGES_REGION` to `auto` for R2. `PACKAGES_BASE_URL` is where the bucket's content is served (include the prefix, if you set one).

**What a release does** for the repositories: `fetch-releases.sh` downloads the packages of the newest `PACKAGES_KEEP` stable releases, verifies the Sigstore signature of each release's `SHA256SUMS` against the release workflow's identity for that very tag, and checks every package against it, before any package is signed with the repository key. The repositories are then rebuilt from scratch, uploaded in an order that never points a client at a file that is not there yet, pruned of what they no longer list, and installed from with real `apt` and `dnf`. For the manifests, `tools/pkgmanifests` fills the version, the date and the checksums of the templates from the same verified `SHA256SUMS`, refuses a release that lacks an asset a template names, and the result is checked against the Scoop and winget schemas.

**The first winget version** is a pull request to `microsoft/winget-pkgs` that you open yourself: render the manifests (`make manifests VERSION=1.2.3 SUMS=SHA256SUMS`, or take the `manifests` artifact of the release run), copy `winget/manifests/…` into your fork, run `winget validate` on Windows, and submit. After it is merged, the workflow opens the pull request for every later version with [winget-releaser](https://github.com/vedantmgoyal9/winget-releaser) (Komac). **The first AUR push** creates the package: the action pushes to `aur.archlinux.org` over SSH, after building the package from the release in an Arch container.

:::note[Two third-party actions receive secrets]
`KSXGitHub/github-actions-deploy-aur` (the AUR key) is pinned to a release tag, which Dependabot keeps current. `vedantmgoyal9/winget-releaser` (the winget token) has no release tags and its documentation asks for `@main`. Give those tokens only the scope they need, use a bot account for them, and pin the actions to a commit of your choosing if your policy asks for it.
:::

## Snap and Flatpak

Both were evaluated and neither is built, for reasons that follow from what Surfmonkey is: a long-running service that drives a browser. This was desk research against the documentation of both projects; no snap or Flatpak was built, because neither `snapd` nor `flatpak-builder` was available where the evaluation was made.

**Snap.** A snap can carry the binary and its embedded browser, and snaps can run as daemons. The obstacle is the browser. Chromium's own sandbox needs the [`browser-support` interface](https://snapcraft.io/docs/reference/interfaces/browser-support-interface/) with `allow-sandbox: true`, which is not connected automatically and which the store reserves for vetted publishers; a snap that asks for it, or that combines `daemon` with `browser-support`, stops in manual review, and a revision that is not approved cannot be released. The documented way out is to turn Chromium's sandbox off (`--no-sandbox`) and rely on snap confinement alone, which gives up the layer that the other installers keep: the packages, the container image and the Helm chart all run the browser with its sandbox on. [Classic confinement](https://snapcraft.io/docs/explanation/security/classic-confinement/) avoids the question and needs an application to the store and `snap install --classic`; the review turns down requests that a strict snap could serve. The same users are served by apt, dnf, Homebrew and the container image, so the review process and a weaker browser sandbox buy little.

**Flatpak.** The [Flatpak FAQ](https://flatpak.org/faq/) says it is designed to run inside a desktop session, with a D-Bus session bus, and "not a good match for a server". Its sandbox has no network by default, it runs applications inside a user's desktop session rather than as system services that start at boot, and [Flathub's requirements](https://docs.flathub.org/docs/for-app-authors/requirements) exclude console software and tools that depend on the host. A self-hosted Flatpak repository would not need Flathub's approval, and would not change that Flatpak is built for desktop sessions.

**What would change this:** a Snap Store declaration that lets a daemon snap use `browser-support` with the sandbox, or a decision to ship a desktop application. Until then, the container image is the portable, sandboxed way to run Surfmonkey where the distribution's own repositories are not an option; see [Docker](/deployment/docker/).
