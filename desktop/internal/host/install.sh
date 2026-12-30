# Installs the newest released agent-sandbox in ~/.local/bin.
set -eu
main() {
  url=https://github.com/kubermatic-labs/agent-sandbox/releases/latest/download
  case "$(uname -s) $(uname -m)" in
    "Linux x86_64") arch=amd64 ;;
    "Linux aarch64") arch=arm64 ;;
    *) echo "There is no release for $(uname -s) $(uname -m)." >&2; exit 1 ;;
  esac
  bin=$HOME/.local/bin
  mkdir -p "$bin"
  tmp=$(mktemp -d "$bin/.agent-sandbox-install.XXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  cd "$tmp"
  curl -fsSL -o checksums.txt "$url/checksums.txt"
  sum=$(grep -E "^[0-9a-f]{64}  agent-sandbox_[0-9A-Za-z.-]+_linux_$arch\.tar\.gz\$" checksums.txt) || { echo "The release has no file for linux_$arch." >&2; exit 1; }
  file=${sum##* }
  echo "Downloading $file"
  curl -fsSL -o "$file" "$url/$file"
  echo "$sum" | sha256sum -c -
  tar -xzf "$file" agent-sandbox
  # Asks the new program for its abilities, as the app does.
  if ! ./agent-sandbox _remote eyJ2ZXJzaW9uIjoxLCJtYXJrZXIiOiJBZ2VudFNhbmRib3hJbnN0YWxsIiwib3AiOiJjaGVjayJ9 2>/dev/null | grep -q '^AgentSandboxInstall$'; then
    echo "$file does not support remote hosts yet. Nothing was changed." >&2
    exit 1
  fi
  mv -f agent-sandbox "$bin/agent-sandbox"
  echo "Installed $bin/agent-sandbox"
}
main
