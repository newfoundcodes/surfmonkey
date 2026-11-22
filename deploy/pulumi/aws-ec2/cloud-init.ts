// The cloud-config that the instance runs at first boot. It installs Surfmonkey
// unless the image has it, and gives the service its settings in a drop-in that
// no package owns, so that upgrades never ask about a changed file. The
// Terraform example (deploy/terraform/aws-ec2) writes the same file.

export interface CloudInit {
  /** SURFMONKEY_* settings for /etc/surfmonkey/cloud.env. */
  environment: Record<string, string>;
  /** Where the .deb comes from. */
  packageUrl: string;
  /** SHA-256 the download has to match; empty skips the check. */
  packageSha256: string;
}

export function cloudInit(c: CloudInit): string {
  // In the order of the names, which is how Terraform lists a map, so that both
  // examples write the same file for the same settings.
  const env = Object.entries(c.environment)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([name, value]) => `      ${name}=${value}\n`)
    .join("");
  const verify = c.packageSha256 === ""
    ? ""
    : `      echo '${c.packageSha256}  /tmp/surfmonkey.deb' | sha256sum -c -\n`;
  return `#cloud-config
package_update: true
write_files:
  - path: /etc/systemd/system/surfmonkey.service.d/10-cloud.conf
    permissions: "0644"
    content: |
      [Service]
      EnvironmentFile=/etc/surfmonkey/cloud.env
  - path: /etc/surfmonkey/cloud.env
    permissions: "0600"
    content: |
${env}runcmd:
  - |
    set -eu
    if ! command -v surfmonkey >/dev/null 2>&1; then
      curl -fsSL --retry 5 -o /tmp/surfmonkey.deb '${c.packageUrl}'
${verify.replace(/^ {6}/gm, "      ")}      DEBIAN_FRONTEND=noninteractive apt-get install -y /tmp/surfmonkey.deb
      rm -f /tmp/surfmonkey.deb
    fi
    systemctl daemon-reload
    systemctl enable surfmonkey
    systemctl restart surfmonkey
`;
}
