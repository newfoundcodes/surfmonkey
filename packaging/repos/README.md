# Signed APT and YUM repositories

Scripts that turn the `.deb` and `.rpm` files of a release into package
repositories that `apt` and `dnf` accept, and publish them to S3-compatible
storage. The release workflow runs them (`.github/workflows/repositories.yml`);
they work the same on a laptop.

| Script | What it does |
| --- | --- |
| `build-apt.sh` | Builds `DIR/apt` from `.deb` files: `pool/`, `dists/stable/main/binary-<arch>/Packages{,.gz,.xz}` with copies by hash, and `InRelease`, `Release` and `Release.gpg` signed with the key. |
| `build-yum.sh` | Builds `DIR/rpm` from `.rpm` files: signs copies of the packages, runs `createrepo_c`, signs `repodata/repomd.xml`. |
| `publish-s3.sh` | Uploads `DIR` to a bucket, in an order that never points clients at what is not there yet, with the right `Cache-Control`. |
| `verify.sh` | Checks a published repository with `apt` and `dnf`, trusting only the key it publishes. |
| `test.sh` | Builds the repositories from stand-in packages with throwaway keys, serves them over HTTP and checks them with the real clients, including what they must refuse. |

```sh
export GPG_KEY_ID=<fingerprint of the signing key>   # GPG_PASSPHRASE too, if it has one
packaging/repos/build-apt.sh --out out --base-url https://packages.example.com surfmonkey_*.deb
packaging/repos/build-yum.sh --out out --base-url https://packages.example.com surfmonkey-*.rpm
packaging/repos/publish-s3.sh --dir out --bucket my-bucket --endpoint https://<account>.r2.cloudflarestorage.com --prune
packaging/repos/verify.sh --base-url https://packages.example.com --version 1.2.3 --fingerprint $GPG_KEY_ID
```

`--base-url` is where `out/` is served. It is baked into the two files users
download to configure their client, `apt/surfmonkey.sources` and
`rpm/surfmonkey.repo`; the repositories themselves use relative paths.

## The signing key

Use a key made for this, with no other use:

```sh
gpg --quick-generate-key "Surfmonkey Packages <packages@example.com>" rsa4096 sign 3y
gpg --armor --export-secret-keys <fingerprint>     # the value of the PACKAGES_GPG_PRIVATE_KEY secret
```

RSA 4096 is verified by every `apt` and `rpm` that is still supported
(Ed25519 is not, on older RHEL). The key can carry a passphrase, given as
`GPG_PASSPHRASE`. The public key is published as `surfmonkey-archive-keyring.asc`
(and `.gpg`) at the root of the repository; users trust only that key, for
only this repository, never the whole system. Extend the expiry before it
passes (`gpg --quick-set-expire`) and re-run the release workflow's
repositories job; replacing the key means every user installs the new one.

## The repositories

- APT: `Suite: stable`, `Component: main`, architectures amd64 and arm64.
  `Acquire-By-Hash` is on, so a client that is halfway through an update while
  a new release is uploaded still finds the indexes it was told about.
- YUM: one repository for x86_64 and aarch64 (clients take their own
  architecture), packages signed (`gpgcheck=1`) and metadata signed
  (`repo_gpgcheck=1`). The packages in the repository are signed copies: they
  differ from the release assets by the signature, and by nothing else.
- Both are rebuilt from scratch from the files they are given. Pass every
  version that should stay installable; the release workflow passes the
  newest few (`PACKAGES_KEEP`).

## Hosting

Any static HTTPS host works. The packages are over 100 MB each (they carry
Chromium), which rules out hosts with a file size limit such as GitHub Pages,
and suits object storage: Amazon S3, Cloudflare R2 (no egress fees),
Backblaze B2, Google Cloud Storage in interoperability mode, MinIO.
`publish-s3.sh` talks to all of them through the AWS CLI and `--endpoint`.
Make the bucket readable by everyone; only the credentials of the upload are
secret.

## Testing

```sh
make repos-test
```

needs `nfpm`, `dpkg-deb`, `apt-ftparchive` (package `apt-utils`), `createrepo_c`,
`rpm`, `gpg`, `dnf` and, for the upload test, `aws` and `moto_server`
(`pip install awscli 'moto[server]'`). Without `dnf` or the upload tools those
parts are skipped with a message; `REQUIRE_DNF=1` and `REQUIRE_S3=1` turn the
skip into a failure, which is what CI uses.
