---
title: macOS
description: Installing the .pkg for Intel, Apple Silicon or Universal, the launch daemon, logs, the embedded browser and Homebrew.
sidebar:
  order: 6
keywords: [macos, pkg, launchd, launch daemon, apple silicon, universal binary, homebrew]
---

## Install

```sh
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /
```

Pick `intel` (x86_64), `apple-silicon` (arm64) or `universal` (both, built with `lipo`). The installer puts the binary at `/usr/local/bin/surfmonkey`, the configuration at `/usr/local/etc/surfmonkey/config.yaml` (a `.default` copy is always installed; the live file is kept on upgrade), state under `/usr/local/var/surfmonkey` and the launch daemon at `/Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist`. The post-install script unpacks the embedded browser into `/usr/local/var/surfmonkey/browser`, verifies it, starts it once to warm it up and loads the daemon right away; nothing has to be present in `/Applications`. The universal package is a fat binary whose Intel and Apple Silicon slices each carry the matching native browser, so no Rosetta is involved on either architecture.

The installer is a standard signed-ready flat package; organisations can distribute it through MDM.

### What the installer checks

The post-install script prints what it did, and the macOS installer keeps the output of package scripts in its log, so an unattended installation (MDM, `installer -pkg`) leaves the evidence behind:

```sh
sudo grep -a "surfmonkey:" /var/log/install.log | tail -n 20
```

```text
surfmonkey: unpacking the embedded browser
surfmonkey: chrome-headless-shell 158.0.8127.36 (mac-arm64): unpacked in 912ms
surfmonkey: the embedded browser was verified
surfmonkey:   embedded      true
surfmonkey:   archive       ok
surfmonkey:   version       158.0.8127.36
surfmonkey:   archiveSha256 093e3e478dd9…
surfmonkey:   sourceSha256  c24d40a37863…
surfmonkey:   installation  ok
surfmonkey:   executable    /usr/local/var/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-darwin-arm64/chrome-headless-shell
surfmonkey: browser warmed up, the first request will be fast
```

(The hashes are shortened here; the installer prints all 64 characters. They are those of the archive inside the binary: compare them with the [release notes](/deployment/verifying-releases/#the-embedded-browser).) A step that does not work prints `WARNING` (with the report of `surfmonkey browser verify`) or a hint to run `sudo surfmonkey doctor --config /usr/local/etc/surfmonkey/config.yaml`, and the installation carries on — the script never fails the package.

## The launch daemon

```xml
<key>ProgramArguments</key>
<array>
  <string>/usr/local/bin/surfmonkey</string>
  <string>serve</string>
  <string>--config</string>
  <string>/usr/local/etc/surfmonkey/config.yaml</string>
</array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>StandardOutPath</key><string>/usr/local/var/log/surfmonkey.log</string>
```

```sh
sudo launchctl bootstrap system /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist   # load
sudo launchctl kickstart -k system/io.github.newfoundcodes.surfmonkey                             # restart
sudo launchctl kill SIGHUP system/io.github.newfoundcodes.surfmonkey                              # reload the configuration
sudo launchctl bootout system/io.github.newfoundcodes.surfmonkey                                  # unload
sudo launchctl print system/io.github.newfoundcodes.surfmonkey | head -20                         # status
tail -f /usr/local/var/log/surfmonkey.log
```

To send the records to the unified log instead of the file, set `logging.format: native` in `config.yaml`. They then show in Console and `log stream --level debug --predicate 'process == "logger" AND eventMessage BEGINSWITH "surfmonkey: "'`, and the plist's log file only receives what the server prints to standard output and standard error, which is the fallback to text when the unified log cannot be reached. See [Native logs](/configuration/logging-metrics-docs/#native-logs).

`KeepAlive` with `SuccessfulExit: false` restarts the daemon after crashes but not after a clean stop. The daemon runs as root by default; to run it as a dedicated user add `UserName`/`GroupName` keys and `chown` the state directories.

## Browser

The daemon runs the Chromium build embedded in `/usr/local/bin/surfmonkey` (`sudo surfmonkey browser info --config /usr/local/etc/surfmonkey/config.yaml` shows version and location). It is Google's signed Chrome for Testing build; because Surfmonkey writes the files itself, Gatekeeper's quarantine does not apply and no prompt appears. Upgrading the package upgrades the browser.

To run Google Chrome, Chromium, Chrome Canary, Brave or Microsoft Edge from `/Applications` or `~/Applications` instead, set `browser.path` to the executable inside the bundle (or `browser.source: system` for detection). On Apple Silicon prefer a native arm64 build; Rosetta builds work but are slower:

```yaml
browser:
  path: /Applications/Google Chrome.app/Contents/MacOS/Google Chrome
```

## Development use

Running the server in a terminal is often more convenient on a Mac than the daemon:

```sh
surfmonkey serve --profile development                # localhost allowed, debug logs, no key needed
surfmonkey shot http://localhost:3000 --full -o local.png
```

## Homebrew

```sh
brew install newfoundcodes/tap/surfmonkey
brew services start surfmonkey
```

The formula installs the release binary (browser included) with the manual pages and completions, unpacks the browser under `$(brew --prefix)/var/surfmonkey/browser` on first start and provides a `brew services` definition that mirrors the launch daemon. It is the template `packaging/homebrew/surfmonkey.rb` with the version and checksums of each release filled in, and the release workflow pushes it to the project's tap, if one is set up; [Package managers](/deployment/package-managers/#homebrew-macos-and-linux) says how.

## Uninstall

```sh
sudo launchctl bootout system/io.github.newfoundcodes.surfmonkey
sudo rm /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist /usr/local/bin/surfmonkey
sudo rm -rf /usr/local/etc/surfmonkey /usr/local/var/surfmonkey /usr/local/var/log/surfmonkey.log
sudo pkgutil --forget io.github.newfoundcodes.surfmonkey
```
