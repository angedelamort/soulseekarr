#!/bin/sh
set -eu

numeric_id() {
  case "$1" in
    ''|*[!0-9]*) return 1 ;;
    *) return 0 ;;
  esac
}

puid=${PUID:-${SOULSEEKARR_UID:-1000}}
pgid=${PGID:-${SOULSEEKARR_GID:-1000}}

if ! numeric_id "$puid" || ! numeric_id "$pgid"; then
  echo "PUID and PGID must be numeric IDs." >&2
  exit 1
fi

is_version=0
for arg in "$@"; do
  if [ "$arg" = "--version" ]; then
    is_version=1
    break
  fi
done

prepare_config() {
  if [ "$is_version" -eq 1 ]; then
    return 0
  fi
  if [ ! -d /config ]; then
    echo "Mount a writable folder at /config." >&2
    exit 1
  fi
  if [ ! -f /config/config.yaml ]; then
    if ! cp /usr/local/share/soulseekarr/config.yaml /config/config.yaml; then
      echo "Cannot create /config/config.yaml: permission denied. Set PUID and PGID to the NAS account that owns the config folder." >&2
      exit 1
    fi
  fi
}

own_path() {
  path=$1
  if [ -e "$path" ]; then
    if ! chown -R "$puid:$pgid" "$path"; then
      echo "Could not set $path ownership to $puid:$pgid. Continuing if that account can already write it." >&2
    fi
  fi
}

if [ "$(id -u)" -eq 0 ]; then
  if [ "$is_version" -eq 0 ]; then
    own_path /config
    own_path /downloads
  fi
  prepare_config
  if [ "$is_version" -eq 0 ] && [ -f /config/config.yaml ]; then
    chown "$puid:$pgid" /config/config.yaml 2>/dev/null || true
    chmod 600 /config/config.yaml 2>/dev/null || true
  fi
  if [ "$#" -eq 0 ]; then
    set -- --config /config/config.yaml
  fi
  exec su-exec "$puid:$pgid" /usr/local/bin/soulseekd "$@"
fi

prepare_config
if [ "$#" -eq 0 ]; then
  set -- --config /config/config.yaml
fi
exec /usr/local/bin/soulseekd "$@"
