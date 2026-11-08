# Homebrew formula template. Release automation fills in the version and checksums.
class Surfmonkey < Formula
  desc "Headless Chromium as an HTTP API"
  homepage "https://newfoundcodes.github.io/surfmonkey"
  version "@VERSION@"
  license "MIT"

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
    (etc/"surfmonkey").mkpath
    (var/"surfmonkey/downloads").mkpath
  end

  service do
    run [opt_bin/"surfmonkey", "serve"]
    keep_alive true
    working_dir var/"surfmonkey"
    log_path var/"log/surfmonkey.log"
    error_log_path var/"log/surfmonkey.log"
  end

  test do
    assert_match "surfmonkey", shell_output("#{bin}/surfmonkey version")
  end
end
