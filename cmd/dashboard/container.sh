#!/bin/sh
set -eu
# Keep the URL and one-use setup codes on a private tmpfs, outside Docker logs.
umask 077
set -- -data /var/lib/relay/profile -owners "$RELAY_OWNERS" -port "$RELAY_PORT"
if [ -n "$RELAY_ORIGIN" ]; then
  set -- "$@" -guest-origin "$RELAY_ORIGIN" -guest-port "$RELAY_GUEST_PORT"
fi
exec /usr/local/bin/relay-park "$@" > /run/relay/setup
