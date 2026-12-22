# Homebrew formula template. tools/pkgmanifests fills in the version and the
# checksums of a release; the release workflow pushes the result to the tap.
class Surfmonkey < Formula
  desc "Headless Chromium as an HTTP API, with the browser embedded in the binary"
  homepage "https://surfmonkey.newfoundcodes.com"
  version "@VERSION@"
  license "AGPL-3.0-only"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/newfoundcodes/surfmonkey/releases/download/v#{version}/surfmonkey-#{version}-darwin-arm64.tar.gz"
      sha256 "@SHA256_DARWIN_ARM64@"
    else
      url "https://github.com/newfoundcodes/surfmonkey/releases/download/v#{version}/surfmonkey-#{version}-darwin-amd64.tar.gz"
      sha256 "@SHA256_DARWIN_AMD64@"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/newfoundcodes/surfmonkey/releases/download/v#{version}/surfmonkey-#{version}-linux-arm64.tar.gz"
      sha256 "@SHA256_LINUX_ARM64@"
    else
      url "https://github.com/newfoundcodes/surfmonkey/releases/download/v#{version}/surfmonkey-#{version}-linux-amd64.tar.gz"
      sha256 "@SHA256_LINUX_AMD64@"
    end
  end

  def install
    bin.install "surfmonkey"
    # Generated from the command table; the archive carries them.
    man1.install Dir["man/*.1"]
    bash_completion.install "completions/surfmonkey.bash" => "surfmonkey"
    zsh_completion.install "completions/_surfmonkey"
    fish_completion.install "completions/surfmonkey.fish"
    (etc/"surfmonkey").mkpath
    (var/"surfmonkey/downloads").mkpath
    (var/"surfmonkey/browser").mkpath
  end

  def caveats
    <<~EOS
      Surfmonkey embeds its own Chromium build; no browser installation is needed.
      It is unpacked into #{var}/surfmonkey/browser on first start, or now (with a
      one-off warm-up so the first request is instant) with:
        surfmonkey browser install --warm --browser.bundle-dir #{var}/surfmonkey/browser
    EOS
  end

  service do
    run [opt_bin/"surfmonkey", "serve", "--browser.bundle-dir", var/"surfmonkey/browser"]
    keep_alive true
    working_dir var/"surfmonkey"
    log_path var/"log/surfmonkey.log"
    error_log_path var/"log/surfmonkey.log"
  end

  test do
    assert_match "surfmonkey", shell_output("#{bin}/surfmonkey version")
  end
end
