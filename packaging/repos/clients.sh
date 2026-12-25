# shellcheck shell=bash
# The package manager clients, isolated from the machine's own configuration:
# each runs against a directory of its own and trusts only the key it is given.
# Sourced by test.sh and verify.sh.

# apt_setup CONFIG-DIR SOURCES-FILE KEY-FILE: a configuration of apt that has
# one repository, the sources file, and trusts the key file for it.
apt_setup() {
  local c="$1"
  rm -rf "$c"
  mkdir -p "$c/apt.conf.d" "$c/sources.list.d" "$c/trusted.gpg.d" "$c/state/lists/partial" "$c/cache/archives/partial"
  : >"$c/status"
  # apt reads this file before the settings of the machine, and it says to look for those nowhere: what a machine sets for
  # its own apt, an architecture variant for one, is not for a client that stands in for another machine.
  printf 'Dir::Etc::main "/dev/null";\nDir::Etc::parts "%s/apt.conf.d";\n' "$c" >"$c/apt.conf"
  sed "s#/etc/apt/keyrings/surfmonkey.asc#$3#" "$2" >"$c/sources.list.d/surfmonkey.sources"
}

# apt_client CONFIG-DIR ARCH TOOL ARGS...: runs apt-get or apt-cache for ARCH.
apt_client() {
  local c="$1" arch="$2" tool="$3"
  shift 3
  APT_CONFIG="$c/apt.conf" "$tool" \
    -o "Dir::Etc::sourcelist=/dev/null" -o "Dir::Etc::sourceparts=$c/sources.list.d" \
    -o "Dir::Etc::trusted=/dev/null" -o "Dir::Etc::trustedparts=$c/trusted.gpg.d" \
    -o "Dir::State=$c/state" -o "Dir::State::status=$c/status" -o "Dir::Cache=$c/cache" \
    -o "APT::Architecture=$arch" -o "APT::Architectures=$arch" \
    -o "APT::Sandbox::User=root" -o "Debug::NoLocking=1" -o "APT::Get::List-Cleanup=0" \
    "$@"
}

# dnf is found as dnf, or, where Debian's build is installed next to a newer
# default Python, as the system Python's dnf.
dnf_bin=()
if dnf --version >/dev/null 2>&1; then
  dnf_bin=(dnf)
elif command -v python3.12 >/dev/null 2>&1 && python3.12 /usr/bin/dnf --version >/dev/null 2>&1; then
  dnf_bin=(python3.12 /usr/bin/dnf)
fi

# dnf_setup CONFIG-DIR REPO-FILE: a configuration of dnf with one repository.
dnf_setup() {
  local c="$1"
  rm -rf "$c"
  mkdir -p "$c/repos" "$c/root" "$c/cache" "$c/persist" "$c/log"
  cp "$2" "$c/repos/"
}

# dnf_client CONFIG-DIR ARGS...: dnf into an empty installation root, so
# nothing of the machine is touched. -y imports the repository key, as a user
# who accepts the prompt does. dnf installs only as root, into a root of its
# own too, so another user runs it with a sudo that does not ask.
dnf_client() {
  local c="$1" status=0 as_root=()
  shift
  [ "$(id -u)" -eq 0 ] || as_root=(sudo -n)
  "${as_root[@]}" "${dnf_bin[@]}" -y --quiet --setopt=reposdir="$c/repos" --setopt=cachedir="$c/cache" \
    --setopt=persistdir="$c/persist" --setopt=logdir="$c/log" --setopt=install_weak_deps=0 \
    --setopt=metadata_expire=0 --setopt=skip_if_unavailable=0 --setopt=check_config_file_age=0 \
    --setopt=pluginconfpath="$c/none" --setopt=tsflags=noscripts,nodocs \
    --releasever=1 --forcearch=x86_64 --installroot="$c/root" "$@" || status=$?
  # What was written as root is given back, for the caller to read and remove.
  [ "${#as_root[@]}" -eq 0 ] || sudo -n chown -R "$(id -u):$(id -g)" "$c"
  return "$status"
}
