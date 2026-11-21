---
title: Windows service
description: Installing the MSI, configuring and controlling the Surfmonkey service, logs, firewall, the embedded browser and unattended installation.
sidebar:
  order: 5
keywords: [windows, msi, service, wix, event log, firewall]
---

## Install

Double-click the installer or run it silently from an elevated PowerShell:

```powershell
msiexec /i Surfmonkey-1.0.0-windows-amd64.msi /qn /l*v surfmonkey-install.log
# unattended, with a pre-provisioned configuration: also start the service
msiexec /i Surfmonkey-1.0.0-windows-amd64.msi /qn STARTSERVICE=1
```

The installer:

- copies `surfmonkey.exe`, `LICENSE.txt` and `README.md` to `C:\Program Files\Surfmonkey` and adds the folder to the system `PATH`;
- registers the **Surfmonkey** Windows service (automatic, delayed start; restarted 5 seconds after a failure, up to three times a day) running `surfmonkey serve --config "C:\ProgramData\Surfmonkey\config.yaml"`;
- creates `C:\ProgramData\Surfmonkey\config.yaml` (never overwritten on upgrade), `…\downloads`, `…\logs` and `…\browser` (where the embedded browser is unpacked on the first start);
- leaves the service **stopped** on first install so you can edit the configuration first. Pass `STARTSERVICE=1` to start it immediately in unattended installations where the configuration is provisioned beforehand.

No browser has to be installed: `surfmonkey.exe` contains Chrome for Testing's `chrome-headless-shell` and unpacks it in a few seconds on the first start (`surfmonkey browser install` does it ahead of time). An `arm64` installer is published for Windows on ARM; it carries the x64 browser, which Windows runs through its emulation layer because no native arm64 headless shell exists.

## Configure and start

```powershell
notepad C:\ProgramData\Surfmonkey\config.yaml
surfmonkey config validate --config C:\ProgramData\Surfmonkey\config.yaml
surfmonkey doctor --config C:\ProgramData\Surfmonkey\config.yaml
Start-Service Surfmonkey
Get-Service Surfmonkey
Invoke-RestMethod http://127.0.0.1:9876/health
```

The packaged configuration binds to `127.0.0.1:9876`, sets `browser.bundleDir` to `C:\ProgramData\Surfmonkey\browser`, `browser.downloadDir` to `C:\ProgramData\Surfmonkey\downloads` and `logging.file` to `C:\ProgramData\Surfmonkey\logs\surfmonkey.log`. Environment variables for the service can be set system-wide (`[Environment]::SetEnvironmentVariable("SURFMONKEY_SECURITY_API_KEYS", "…", "Machine")`) followed by a service restart.

## Service control

```powershell
Stop-Service Surfmonkey
Restart-Service Surfmonkey
sc.exe qc Surfmonkey            # configuration
sc.exe qfailure Surfmonkey      # recovery actions
```

The binary detects when it is started by the Service Control Manager and reports start/stop/shutdown states correctly, so `Stop-Service` triggers the same graceful shutdown as `SIGTERM` on Linux.

Windows has no `SIGHUP`; a parameter change is its reload. After editing the configuration file, `sc.exe control Surfmonkey paramchange` applies the URL policy, limits, guard thresholds, log level, request sampling, named keys and registered scripts without dropping sessions, and `POST /api/v1/admin/reload` does the same from any machine. The log records what changed and what needs a restart ([Reloading the configuration](/operations/reload/)).

## Browser

The service runs the embedded browser from `C:\ProgramData\Surfmonkey\browser`. `surfmonkey browser info --config C:\ProgramData\Surfmonkey\config.yaml` shows the version and whether it has been unpacked; `surfmonkey doctor` launches it. Upgrading the MSI upgrades the browser (the new version is unpacked on the next start) and uninstalling removes the folder.

To use Google Chrome, Microsoft Edge (preinstalled on Windows 10/11 and Server 2022), Chromium or Brave instead, set `browser.path` or `browser.source: system`; the detection looks in `Program Files`, `Program Files (x86)` and `LocalAppData`. The service runs as `LocalSystem` by default, whose profile differs from your user's: per-user Chrome installs under *your* `LocalAppData` are not visible to it, so install such a browser machine-wide.

To run the service under a dedicated account: `sc.exe config Surfmonkey obj= ".\svc-surfmonkey" password= "…"` and grant that account modify rights on `C:\ProgramData\Surfmonkey` (including the `browser` folder, which it must be able to write on the first start).

## Logs

Logs are appended to `C:\ProgramData\Surfmonkey\logs\surfmonkey.log` (`logging.file`). There is no built-in rotation; schedule a task that stops the service, rotates the file and starts it again, or ship the file with your log agent. Set `logging.format: json` for structured ingestion.

To use the Windows event log instead, clear `logging.file` and set `logging.format: native`: every record is written to the *Application* log as source `Surfmonkey` (event IDs 100, 200, 300 and 400 for debug, info, warning and error), which Event Viewer, Windows Event Forwarding and most agents already collect, and which Windows ages by its own size limit. The MSI registers the source. Query it with `Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='Surfmonkey'} -MaxEvents 50`. See [Native logs](/configuration/logging-metrics-docs/#native-logs).

## Firewall

The installer does not open ports. If other machines must reach the API, bind to `0.0.0.0`, set API keys and add a rule:

```powershell
New-NetFirewallRule -DisplayName "Surfmonkey API" -Direction Inbound -Protocol TCP -LocalPort 9876 -Action Allow
```

## Upgrade and uninstall

Run the newer MSI; it upgrades in place, keeps the configuration, stops the service for the file swap and starts it again. Uninstall from *Apps & features* or:

```powershell
msiexec /x Surfmonkey-1.0.0-windows-amd64.msi /qn
```

The unpacked browser is removed; configuration and data under `C:\ProgramData\Surfmonkey` are kept — delete the folder to remove them.
