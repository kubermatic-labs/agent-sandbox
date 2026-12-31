#!/usr/bin/env bash
# Installs a package in a clean container, as root, and checks that the app starts.
#
# usage: podman run --rm -v "$PWD:/src:ro" debian:13 /src/desktop/packaging/test-install.sh PACKAGE
#   PACKAGE is relative to desktop/dist. SHOT=FILE saves a screenshot.
set -euo pipefail
pkg="$(cd "$(dirname "$0")/../dist" && pwd)/$1"

case $pkg in
*.deb)
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  apt-get install -qy --no-install-recommends "$pkg"
  apt-get install -qy --no-install-recommends xvfb xdotool dbus ${SHOT:+imagemagick}
  ;;
*.rpm)
  # The package is not signed yet.
  dnf install -qy --nogpgcheck --setopt=install_weak_deps=False "$pkg"
  dnf install -qy --setopt=install_weak_deps=False xorg-x11-server-Xvfb xdotool dbus-daemon ${SHOT:+ImageMagick}
  ;;
esac >/tmp/install.log 2>&1 || { tail -30 /tmp/install.log >&2; exit 1; }

podman --version
agent-sandbox version
useradd -m tester
# WebKit's own sandbox does not start inside an unprivileged container.
SHOT="${SHOT:-}" runuser -u tester -- env DISPLAY=:9 GDK_BACKEND=x11 WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1 \
  dbus-run-session -- bash -euo pipefail -c '
    Xvfb :9 -screen 0 1200x800x24 >/dev/null 2>&1 &
    sleep 1
    agent-sandbox-desktop >/tmp/app.log 2>&1 &
    app=$!
    timeout 30 xdotool search --sync --onlyvisible --name "^agent-sandbox$" >/dev/null || { cat /tmp/app.log; exit 1; }
    sleep 8
    [ -z "$SHOT" ] || import -window root "$SHOT"
    kill -TERM $app
    wait $app || { echo "the app ended with $?"; cat /tmp/app.log; exit 1; }
  '
echo "$1: installed, started and stopped"
