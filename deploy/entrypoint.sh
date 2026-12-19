#!/bin/sh
set -eu
if [ ! -f /config/config.yaml ]; then
  cp /usr/local/share/soulseekarr/config.yaml /config/config.yaml
fi
if [ "$#" -eq 0 ]; then
  set -- --config /config/config.yaml
fi
exec /usr/local/bin/soulseekd "$@"
