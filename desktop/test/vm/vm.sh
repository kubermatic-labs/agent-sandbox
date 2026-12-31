#!/usr/bin/env bash
# Boots a Linux VM as the remote host for the desktop app's tests (desktop spec 8).
#
#   vm.sh test [go test flags]   boot a VM, run the tests, and remove it again
#   vm.sh up DIR                 boot a VM and leave it running
#   vm.sh logs DIR               save its logs in DIR/logs, without secrets
#   vm.sh down DIR               stop it and delete its disk, keys and passwords
#
# It needs the CLI in dist/ (make build), podman, ssh, openssl and curl. QEMU runs
# in a rootless container. Nothing here uses ~/.ssh or root.
#
# ASB_VM_ACCEL is tcg (the default: software emulation, slow, but it needs no
# rights) or kvm, which fails if /dev/kvm cannot be used. ASB_VM_TIMEOUT is how
# many seconds one step may take.
set -euo pipefail
umask 077

# Fedora 45 has podman 6. The checksum is from Fedora's signed CHECKSUM file;
# check its signature (https://fedoraproject.org/security) when changing it.
image=Fedora-Cloud-Base-Generic-44-1.7.x86_64.qcow2
sha256=28680fe5b371a5a82ebf43a31926e086a168e59949d03969c5093e7071f90b7f
url=https://dl.fedoraproject.org/pub/fedora/linux/releases/44/Cloud/x86_64/images/$image

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../../.." && pwd)
cache=${ASB_VM_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/agent-sandbox-vm}
cli=${ASB_VM_CLI:-$repo/dist/agent-sandbox}

accel=${ASB_VM_ACCEL:-tcg}
say() { echo "vm.sh: $*" >&2; }
die() { say "$*"; exit 1; }

case $accel in
  tcg) cpu=max device=() timeout=1800 ;;
  kvm) cpu=host device=(--device /dev/kvm) timeout=300 ;;
  *) die "ASB_VM_ACCEL must be tcg or kvm, not $accel" ;;
esac
export ASB_VM_TIMEOUT=${ASB_VM_TIMEOUT:-$timeout}

# in_vm runs a command as the VM's administrator.
in_vm() { ssh -F "$dir/ssh_config" -o ConnectTimeout=10 admin "$@"; }

# tool runs a QEMU program in a container that sees only the VM's directory and
# the image.
tool() {
  podman run --rm --name "$container" --network host "${device[@]}" --security-opt label=disable \
    -v "$dir:$dir" -v "$cache:$cache:ro" localhost/asb-vm-qemu "$@"
}

build_tools() {
  podman build -q -t localhost/asb-vm-qemu - >/dev/null <<'END'
FROM docker.io/library/ubuntu:24.04
RUN apt-get update && apt-get install -y --no-install-recommends cloud-image-utils qemu-system-x86 qemu-utils && rm -rf /var/lib/apt/lists/*
END
}

get_image() {
  mkdir -p "$cache"
  if ! echo "$sha256  $cache/$image" | sha256sum -c --status >/dev/null 2>&1; then
    say "downloading $image"
    curl -fsSL --retry 3 -o "$cache/$image.part" "$url"
    echo "$sha256  $cache/$image.part" | sha256sum -c --quiet
    mv "$cache/$image.part" "$cache/$image"
  fi
}

# write_config makes the keys and passwords of this VM, and what cloud-init and
# ssh need. secrets has everything that must not get into a log.
write_config() {
  ssh-keygen -q -t ed25519 -N '' -C test -f "$dir/key"
  ssh-keygen -q -t ed25519 -N '' -C test -f "$dir/host_key"
  openssl rand -hex 16 >"$dir/password"
  local hash
  hash=$(openssl passwd -6 -stdin <"$dir/password")
  # Short lines, such as the last one of a key, could match anything.
  { cat "$dir/password"; echo "$hash"; sed '/^-----/d' "$dir/key" "$dir/host_key"; } | grep -E '.{20}' >"$dir/secrets"

  cat >"$dir/ssh_config" <<END
Host admin
  User admin
Host vm
  User dev
Host vm-password
  User dev
  PubkeyAuthentication no
  UserKnownHostsFile $dir/known_hosts_password
Host *
  HostName 127.0.0.1
  Port $port
  IdentityFile $dir/key
  IdentitiesOnly yes
  IdentityAgent none
  UserKnownHostsFile $dir/known_hosts
  GlobalKnownHostsFile /dev/null
  StrictHostKeyChecking yes
  ServerAliveInterval 10
  LogLevel ERROR
END
  echo "[127.0.0.1]:$port $(cat "$dir/host_key.pub")" >"$dir/known_hosts"

  # dev is the user the app logs in as. admin looks from outside, so that it
  # does not add to dev's logins.
  echo "instance-id: asb-$port" >"$dir/meta-data"
  cat >"$dir/user-data" <<END
#cloud-config
hostname: asb-vm
ssh_pwauth: true
disable_root: true
ssh_deletekeys: true
ssh_keys:
  ed25519_private: |
$(sed 's/^/    /' "$dir/host_key")
  ed25519_public: $(cat "$dir/host_key.pub")
users:
  - name: admin
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    ssh_authorized_keys: ["$(cat "$dir/key.pub")"]
  - name: dev
    lock_passwd: false
    hashed_passwd: "$hash"
    shell: /bin/bash
    ssh_authorized_keys: ["$(cat "$dir/key.pub")"]
write_files:
  - path: /etc/ssh/sshd_config.d/10-test.conf
    content: |
      LogLevel VERBOSE
  - path: /etc/systemd/journald.conf.d/10-test.conf
    content: |
      [Journal]
      Storage=persistent
  - path: /etc/dnf/libdnf5.conf.d/10-test.conf
    content: |
      [main]
      install_weak_deps=False
packages: [podman, tmux, git-core, gnome-keyring]
END
}

up() {
  if [ "$accel" = kvm ] && ! { [ -r /dev/kvm ] && [ -w /dev/kvm ]; }; then die "/dev/kvm is missing or you may not use it"; fi
  [ -x "$cli" ] || die "there is no $cli; run make build"
  mkdir -p "$dir"
  dir=$(cd "$dir" && pwd)
  [ ! -e "$dir/disk.qcow2" ] || die "$dir has a VM already"
  get_image
  build_tools
  port=$((RANDOM % 20000 + 20000))
  while (: >"/dev/tcp/127.0.0.1/$port") 2>/dev/null; do port=$((port + 1)); done
  container=asb-vm-$port
  echo "$container" >"$dir/container"
  write_config
  tool qemu-img create -q -f qcow2 -F qcow2 -b "$cache/$image" "$dir/disk.qcow2" 20G
  tool cloud-localds "$dir/seed.iso" "$dir/user-data" "$dir/meta-data"

  say "booting $image with $accel in $dir"
  tool qemu-system-x86_64 -machine "q35,accel=$accel" -cpu $cpu -smp "${ASB_VM_CPUS:-4}" -m "${ASB_VM_MEMORY:-4096}" \
    -nodefaults -display none -serial "file:$dir/console.log" -qmp "unix:$dir/qmp.sock,server=on,wait=off" \
    -device virtio-rng-pci -drive "file=$dir/disk.qcow2,if=virtio,discard=unmap" -drive "file=$dir/seed.iso,if=virtio,format=raw,readonly=on" \
    -netdev "user,id=net,hostfwd=tcp:127.0.0.1:$port-:22" -device virtio-net-pci,netdev=net,id=nic \
    </dev/null >"$dir/qemu.log" 2>&1 &
  local pid=$!

  local end=$((SECONDS + ASB_VM_TIMEOUT))
  until in_vm true 2>/dev/null; do
    kill -0 $pid 2>/dev/null || die "QEMU ended: $(cat "$dir/qemu.log")"
    [ $SECONDS -lt $end ] || die "the VM does not answer after $ASB_VM_TIMEOUT seconds"
    sleep 2
  done
  say "installing packages"
  timeout "$ASB_VM_TIMEOUT" ssh -F "$dir/ssh_config" admin sudo cloud-init status --wait >/dev/null || die "cloud-init failed: $(in_vm sudo cloud-init status --long)"
  # shellcheck disable=SC2016 # for the VM's shell
  in_vm 'case $(podman --version) in "podman version 5."*) ;; *) podman --version; exit 1 ;; esac' >&2 || die "the VM needs podman 5"

  # As a user would install it, plus a base image that has a stand-in for the
  # agent instead of the real ones.
  local as_dev='sudo -u dev sh -c'
  in_vm "$as_dev 'cd && mkdir -p .local/bin && cat >.local/bin/agent-sandbox && chmod 755 .local/bin/agent-sandbox'" <"$cli"
  tar -C "$here/base" -c . | in_vm "$as_dev 'cd && mkdir -p .config/agent-sandbox/base/fedora && tar -C .config/agent-sandbox/base/fedora -x --no-same-permissions'"
  say "ready: ASB_VM=$dir ASB_VM_TIMEOUT=$ASB_VM_TIMEOUT"
}

logs() {
  mkdir -p "$dir/logs"
  cp "$dir/console.log" "$dir/qemu.log" "$dir/logs/" 2>/dev/null || true
  in_vm 'sudo journalctl --no-pager -o short-precise' >"$dir/logs/journal.log" 2>"$dir/logs/journal.err" || say "the VM gives no journal"
  local f
  for f in "$dir"/logs/*; do
    if grep -qF -f "$dir/secrets" "$f"; then
      rm "$f"
      die "$(basename "$f") had a secret in it and was deleted"
    fi
  done
}

down() {
  [ ! -e "$dir/container" ] || podman rm -f -t 0 "$(cat "$dir/container")" >/dev/null 2>&1 || true
  (cd "$dir" && rm -f disk.qcow2 seed.iso user-data meta-data key key.pub host_key host_key.pub password secrets known_hosts* ssh_config qmp.sock container)
}

finish() {
  local code=$?
  if [ $code != 0 ] && [ -e "$dir/secrets" ]; then
    logs || true
    say "the logs are in $dir/logs"
  fi
  down
}

run_tests() {
  dir=${ASB_VM_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/asb-vm.XXXXXX")}
  trap finish EXIT
  up
  mkdir -p "$dir/logs"
  (cd "$repo/desktop" && ASB_VM=$dir ASB_REQUIRE_VM=1 go test -tags integration -count=1 -timeout "$((ASB_VM_TIMEOUT * 6))s" -v -run '^TestVM' "$@" ./test) 2>&1 | tee "$dir/logs/test.log"
}

case ${1:-} in
  test) shift; run_tests "$@" ;;
  up | logs | down) [ $# = 2 ] || die "usage: vm.sh $1 DIR"; dir=$2; "$1" ;;
  *) die "usage: vm.sh test | up DIR | logs DIR | down DIR" ;;
esac
